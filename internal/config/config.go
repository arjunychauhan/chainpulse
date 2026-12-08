// Package config loads and validates ChainPulse YAML configuration files.
package config

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

const (
	// DefaultTimeout is the RPC check timeout used when a config file does
	// not set one, and the default for the --timeout flag.
	DefaultTimeout = 10 * time.Second

	// MaxTimeout is the longest accepted RPC check timeout.
	MaxTimeout = 10 * time.Minute

	// DefaultBlockLagThreshold is the block lag threshold used when a config
	// file does not set one.
	DefaultBlockLagThreshold uint64 = 3
)

// Config is a validated ChainPulse configuration.
type Config struct {
	Timeout           time.Duration
	RPCs              []RPCConfig
	BlockLagThreshold uint64
}

// RPCConfig is one endpoint to check.
type RPCConfig struct {
	Name string
	URL  string
}

// ValidationError lists every problem found in a configuration.
type ValidationError struct {
	Problems []string
}

func (e *ValidationError) Error() string {
	var b strings.Builder

	b.WriteString("invalid configuration:")
	for _, p := range e.Problems {
		b.WriteString("\n  - ")
		b.WriteString(p)
	}

	return b.String()
}

// rawConfig mirrors the YAML file. Pointers distinguish omitted fields from
// explicit zero values.
type rawConfig struct {
	Timeout           *duration   `yaml:"timeout"`
	BlockLagThreshold *blockCount `yaml:"block_lag_threshold"`
	RPCs              []rawRPC    `yaml:"rpcs"`
}

type rawRPC struct {
	Name string `yaml:"name"`
	URL  string `yaml:"url"`
}

// fieldErrorf reports a problem with one value in the YAML file. Returning
// a *yaml.TypeError, rather than a plain error, lets yaml.v3 record it and
// keep decoding, so later problems are reported too.
func fieldErrorf(format string, args ...any) error {
	return &yaml.TypeError{Errors: []string{fmt.Sprintf(format, args...)}}
}

// duration is a time.Duration that must be written with a unit, such as 5s.
// yaml.v3 would otherwise read a bare number like 5 as 5 nanoseconds.
type duration time.Duration

func (d *duration) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind != yaml.ScalarNode || n.Tag != "!!str" {
		return fieldErrorf("line %d: %q is not a valid duration; use a value with a unit, such as 5s or 500ms",
			n.Line, n.Value)
	}

	v, err := time.ParseDuration(n.Value)
	if err != nil {
		return fieldErrorf("line %d: %q is not a valid duration; use a value with a unit, such as 5s or 500ms",
			n.Line, n.Value)
	}

	*d = duration(v)

	return nil
}

// blockCount is a non-negative whole number of blocks.
type blockCount uint64

func (c *blockCount) UnmarshalYAML(n *yaml.Node) error {
	var v int64
	if n.Kind != yaml.ScalarNode || n.Tag != "!!int" || n.Decode(&v) != nil {
		return fieldErrorf("line %d: block_lag_threshold must be a whole number of blocks, got %q",
			n.Line, n.Value)
	}

	if v < 0 {
		return fieldErrorf("line %d: block_lag_threshold must not be negative, got %d", n.Line, v)
	}

	*c = blockCount(v)

	return nil
}

// Load reads, parses and validates the configuration file at path. Omitted
// timeout and block_lag_threshold values get their defaults.
func Load(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}

	cfg, err := Parse(data)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}

	return cfg, nil
}

// Parse parses and validates configuration YAML.
func Parse(data []byte) (*Config, error) {
	var raw rawConfig

	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)

	if err := dec.Decode(&raw); err != nil {
		if errors.Is(err, io.EOF) {
			return nil, &ValidationError{Problems: []string{"config file is empty"}}
		}
		return nil, decodeError(err)
	}

	cfg := &Config{
		Timeout:           DefaultTimeout,
		BlockLagThreshold: DefaultBlockLagThreshold,
		RPCs:              make([]RPCConfig, 0, len(raw.RPCs)),
	}

	if raw.Timeout != nil {
		cfg.Timeout = time.Duration(*raw.Timeout)
	}

	if raw.BlockLagThreshold != nil {
		cfg.BlockLagThreshold = uint64(*raw.BlockLagThreshold)
	}

	for _, rpc := range raw.RPCs {
		cfg.RPCs = append(cfg.RPCs, RPCConfig{
			Name: strings.TrimSpace(rpc.Name),
			URL:  strings.TrimSpace(rpc.URL),
		})
	}

	if err := cfg.Validate(); err != nil {
		return nil, err
	}

	return cfg, nil
}

// Validate reports every problem in c as a *ValidationError, or returns nil.
func (c *Config) Validate() error {
	var problems []string

	if c.Timeout <= 0 {
		problems = append(problems, "timeout must be greater than zero")
	} else if c.Timeout > MaxTimeout {
		problems = append(problems, fmt.Sprintf("timeout must be at most %s, got %s", MaxTimeout, c.Timeout))
	}

	if len(c.RPCs) == 0 {
		problems = append(problems, "rpcs must list at least one RPC")
	}

	firstUse := make(map[string]int, len(c.RPCs))

	for i, rpc := range c.RPCs {
		where := fmt.Sprintf("rpcs[%d]", i)
		if rpc.Name != "" {
			where = fmt.Sprintf("rpcs[%d] (%s)", i, rpc.Name)
		}

		if rpc.Name == "" {
			problems = append(problems, where+": name is required")
		} else if j, seen := firstUse[rpc.Name]; seen {
			problems = append(problems, fmt.Sprintf("%s: duplicate name, also used by rpcs[%d]", where, j))
		} else {
			firstUse[rpc.Name] = i
		}

		if rpc.URL == "" {
			problems = append(problems, where+": url is required")
		} else if err := ValidateRPCURL(rpc.URL); err != nil {
			problems = append(problems, fmt.Sprintf("%s: url %v", where, err))
		}
	}

	if len(problems) > 0 {
		return &ValidationError{Problems: problems}
	}

	return nil
}

// ValidateRPCURL checks that raw is an absolute http or https URL with a
// host. Errors never include the URL itself, which may contain API keys.
func ValidateRPCURL(raw string) error {
	// Without "://", url.Parse reads "host:port" as a scheme and opaque data.
	if !strings.Contains(raw, "://") {
		return errors.New("must start with http:// or https://")
	}

	u, err := url.Parse(raw)
	if err != nil {
		return errors.New("is not a valid URL")
	}

	switch strings.ToLower(u.Scheme) {
	case "http", "https":
	case "":
		return errors.New("must start with http:// or https://")
	default:
		return fmt.Errorf("must use http or https, got %q", u.Scheme)
	}

	if u.Hostname() == "" {
		return errors.New("must include a host")
	}

	return nil
}

var (
	unknownFieldRe = regexp.MustCompile(`^line (\d+): field (\S+) not found in type \S+$`)
	wrongTypeRe    = regexp.MustCompile(`^line (\d+): cannot unmarshal !!(\w+)(?: .*)? into (\S+)$`)
)

// goTypeNames describes the decoding targets in yaml.v3 type errors.
var goTypeNames = map[string]string{
	"config.rawConfig": "a mapping of options",
	"[]config.rawRPC":  "a list of RPCs",
	"config.rawRPC":    "an RPC with name and url",
	"string":           "a string",
}

// decodeError turns yaml.v3 errors into messages that refer to the config
// file rather than ChainPulse's internal types.
func decodeError(err error) error {
	var typeErr *yaml.TypeError
	if !errors.As(err, &typeErr) {
		return &ValidationError{Problems: []string{"invalid YAML: " + strings.TrimPrefix(err.Error(), "yaml: ")}}
	}

	problems := make([]string, 0, len(typeErr.Errors))

	for _, e := range typeErr.Errors {
		if m := unknownFieldRe.FindStringSubmatch(e); m != nil {
			problems = append(problems, fmt.Sprintf("line %s: unknown option %q", m[1], m[2]))
			continue
		}

		if m := wrongTypeRe.FindStringSubmatch(e); m != nil {
			want, ok := goTypeNames[m[3]]
			if !ok {
				want = m[3]
			}
			problems = append(problems, fmt.Sprintf("line %s: expected %s, got a YAML %s", m[1], want, m[2]))
			continue
		}

		problems = append(problems, e)
	}

	return &ValidationError{Problems: problems}
}
