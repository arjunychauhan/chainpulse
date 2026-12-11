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

	// DefaultAlertConfirmRounds is how many rounds in a row a new status
	// must hold before watch alerts on it, when a config file does not say.
	DefaultAlertConfirmRounds = 1

	// MaxAlertConfirmRounds is the largest accepted alert_confirm_rounds.
	MaxAlertConfirmRounds = 100

	// MinAlertRepeatInterval is the shortest accepted alert_repeat_interval,
	// so that reminders cannot flood a chat channel.
	MinAlertRepeatInterval = time.Minute
)

// Config is a validated ChainPulse configuration.
type Config struct {
	Timeout           time.Duration
	RPCs              []RPCConfig
	BlockLagThreshold uint64

	// Webhooks receive alerts from watch when an RPC's status changes.
	Webhooks []WebhookConfig

	// AlertConfirmRounds is how many rounds in a row an RPC must keep a new
	// status before watch alerts on it. 1 alerts at once.
	AlertConfirmRounds int

	// AlertRepeatInterval, if not zero, is how often watch repeats the alert
	// for an RPC that stays LAGGING or FAILED.
	AlertRepeatInterval time.Duration
}

// RPCConfig is one endpoint to check.
type RPCConfig struct {
	Name string
	URL  string
}

// WebhookFormat selects the body of the requests sent to a webhook.
type WebhookFormat string

const (
	// WebhookJSON sends ChainPulse's own JSON event.
	WebhookJSON WebhookFormat = "json"

	// WebhookSlack sends a Slack incoming-webhook message.
	WebhookSlack WebhookFormat = "slack"

	// WebhookDiscord sends a Discord webhook message.
	WebhookDiscord WebhookFormat = "discord"
)

// WebhookConfig is one endpoint that receives alerts.
type WebhookConfig struct {
	Name   string
	URL    string
	Format WebhookFormat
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
	Timeout           *duration    `yaml:"timeout"`
	BlockLagThreshold *blockCount  `yaml:"block_lag_threshold"`
	RPCs              []rawRPC     `yaml:"rpcs"`
	Webhooks          []rawWebhook `yaml:"webhooks"`

	AlertConfirmRounds  *roundCount `yaml:"alert_confirm_rounds"`
	AlertRepeatInterval *duration   `yaml:"alert_repeat_interval"`
}

type rawWebhook struct {
	Name   string `yaml:"name"`
	URL    string `yaml:"url"`
	Format string `yaml:"format"`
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

// roundCount is a whole number of rounds.
type roundCount int

func (c *roundCount) UnmarshalYAML(n *yaml.Node) error {
	var v int
	if n.Kind != yaml.ScalarNode || n.Tag != "!!int" || n.Decode(&v) != nil {
		return fieldErrorf("line %d: alert_confirm_rounds must be a whole number of rounds, got %q",
			n.Line, n.Value)
	}

	*c = roundCount(v)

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
		Timeout:            DefaultTimeout,
		BlockLagThreshold:  DefaultBlockLagThreshold,
		RPCs:               make([]RPCConfig, 0, len(raw.RPCs)),
		AlertConfirmRounds: DefaultAlertConfirmRounds,
	}

	if raw.AlertConfirmRounds != nil {
		cfg.AlertConfirmRounds = int(*raw.AlertConfirmRounds)
	}

	if raw.AlertRepeatInterval != nil {
		cfg.AlertRepeatInterval = time.Duration(*raw.AlertRepeatInterval)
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

	for _, hook := range raw.Webhooks {
		format := WebhookFormat(strings.ToLower(strings.TrimSpace(hook.Format)))
		if format == "" {
			format = WebhookJSON
		}

		cfg.Webhooks = append(cfg.Webhooks, WebhookConfig{
			Name:   strings.TrimSpace(hook.Name),
			URL:    strings.TrimSpace(hook.URL),
			Format: format,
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

	problems = append(problems, validateWebhooks(c.Webhooks)...)

	if c.AlertConfirmRounds < 1 || c.AlertConfirmRounds > MaxAlertConfirmRounds {
		problems = append(problems, fmt.Sprintf("alert_confirm_rounds must be between 1 and %d, got %d",
			MaxAlertConfirmRounds, c.AlertConfirmRounds))
	}

	if c.AlertRepeatInterval < 0 {
		problems = append(problems, "alert_repeat_interval must not be negative")
	} else if c.AlertRepeatInterval > 0 && c.AlertRepeatInterval < MinAlertRepeatInterval {
		problems = append(problems, fmt.Sprintf("alert_repeat_interval must be 0 (off) or at least %s, got %s",
			MinAlertRepeatInterval, c.AlertRepeatInterval))
	}

	if len(problems) > 0 {
		return &ValidationError{Problems: problems}
	}

	return nil
}

// validateWebhooks reports every problem in hooks. Webhook URLs are secrets,
// like RPC URLs, and never appear in the problems.
func validateWebhooks(hooks []WebhookConfig) []string {
	var problems []string

	firstUse := make(map[string]int, len(hooks))

	for i, hook := range hooks {
		where := fmt.Sprintf("webhooks[%d]", i)
		if hook.Name != "" {
			where = fmt.Sprintf("webhooks[%d] (%s)", i, hook.Name)
		}

		if hook.Name == "" {
			problems = append(problems, where+": name is required")
		} else if j, seen := firstUse[hook.Name]; seen {
			problems = append(problems, fmt.Sprintf("%s: duplicate name, also used by webhooks[%d]", where, j))
		} else {
			firstUse[hook.Name] = i
		}

		if hook.URL == "" {
			problems = append(problems, where+": url is required")
		} else if err := ValidateRPCURL(hook.URL); err != nil {
			problems = append(problems, fmt.Sprintf("%s: url %v", where, err))
		}

		switch hook.Format {
		case WebhookJSON, WebhookSlack, WebhookDiscord:
		default:
			problems = append(problems, fmt.Sprintf("%s: format must be json, slack or discord, got %q", where, hook.Format))
		}
	}

	return problems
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
	"config.rawConfig":    "a mapping of options",
	"[]config.rawRPC":     "a list of RPCs",
	"config.rawRPC":       "an RPC with name and url",
	"[]config.rawWebhook": "a list of webhooks",
	"config.rawWebhook":   "a webhook with name, url and format",
	"string":              "a string",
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
