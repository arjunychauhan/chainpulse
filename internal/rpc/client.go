package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

type Client struct {
	URL        string
	HTTPClient *http.Client
}
type RPCRequest struct {
	JSONRPC string        `json:"jsonrpc"`
	Method  string        `json:"method"`
	Params  []interface{} `json:"params"`
	ID      int           `json:"id"`
}

type RPCError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type RPCResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      int             `json:"id"`
	Result  json.RawMessage `json:"result"`
	Error   *RPCError       `json:"error"`
}

func NewClient(url string) *Client {
	return &Client{
		URL:        url,
		HTTPClient: &http.Client{},
	}
}

func (c *Client) Call(ctx context.Context, method string) ([]byte, error) {
	request := RPCRequest{
		JSONRPC: "2.0",
		Method:  method,
		Params:  []interface{}{},
		ID:      1,
	}

	data, err := json.Marshal(request)
	if err != nil {
		return nil, err
	}

	req, err := http.NewRequestWithContext(ctx, "POST", c.URL, bytes.NewReader(data))
	if err != nil {
		// The parse error would quote the URL, which may hold an API key.
		return nil, errors.New("invalid RPC URL")
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.HTTPClient.Do(req)
	if err != nil {
		return nil, redactURL(err)
	}

	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("HTTP error: %d", resp.StatusCode)
	}

	body, err := io.ReadAll(resp.Body)

	if err != nil {
		return nil, err
	}

	return body, nil
}

func (c *Client) call(ctx context.Context, method string) (json.RawMessage, time.Duration, error) {
	start := time.Now()
	data, err := c.Call(ctx, method)
	latency := time.Since(start)

	if err != nil {
		return nil, latency, err
	}

	var response RPCResponse
	err = json.Unmarshal(data, &response)

	if err != nil {
		return nil, latency, err
	}

	if response.Error != nil {
		return nil, latency, fmt.Errorf("RPC error: %s", response.Error.Message)
	}

	return response.Result, latency, nil
}

func (c *Client) callUint64(ctx context.Context, method string) (result uint64, latency time.Duration, err error) {
	data, latency, err := c.call(ctx, method)

	if err != nil {
		return 0, latency, err
	}
	var resultHex string

	err = json.Unmarshal(data, &resultHex)
	if err != nil {
		return
	}

	result, err = strconv.ParseUint(resultHex, 0, 64)

	if err != nil {
		return
	}

	return
}

func (c *Client) ChainID(ctx context.Context) (uint64, time.Duration, error) {
	return c.callUint64(ctx, "eth_chainId")
}

func (c *Client) BlockNumber(ctx context.Context) (uint64, time.Duration, error) {
	return c.callUint64(ctx, "eth_blockNumber")

}

// redactURL drops the request URL from an *url.Error, which would otherwise
// print it in full, API key included, as in
// `Post "https://host/KEY": dial tcp: ...`. The underlying error, such as
// context.DeadlineExceeded, is kept for errors.Is.
func redactURL(err error) error {
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		return fmt.Errorf("%s request failed: %w", urlErr.Op, urlErr.Err)
	}
	return err
}
