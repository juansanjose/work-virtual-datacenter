package agents

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"
)

type ClientConfig struct {
	URL       string `json:"url"`
	TokenFile string `json:"token_file"`
}
type Client struct {
	URL, Token string
	HTTP       *http.Client
}

func LoadClient(path string) (*Client, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var c ClientConfig
	if err = json.Unmarshal(b, &c); err != nil {
		return nil, err
	}
	if !strings.HasPrefix(c.URL, "http://127.0.0.1:") && !strings.HasPrefix(c.URL, "https://") {
		return nil, fmt.Errorf("client URL must use loopback HTTP or HTTPS")
	}
	b, err = os.ReadFile(c.TokenFile)
	if err != nil {
		return nil, err
	}
	token := strings.TrimSpace(string(b))
	if token == "" {
		return nil, fmt.Errorf("empty client token")
	}
	return &Client{URL: strings.TrimRight(c.URL, "/"), Token: token, HTTP: &http.Client{Timeout: 30 * time.Second}}, nil
}
func (c *Client) Request(ctx context.Context, method, path string, body []byte) (json.RawMessage, error) {
	if !strings.HasPrefix(path, "/v1/") {
		return nil, fmt.Errorf("only /v1 paths are supported")
	}
	r, err := http.NewRequestWithContext(ctx, method, c.URL+path, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	r.Header.Set("Authorization", "Bearer "+c.Token)
	r.Header.Set("Content-Type", "application/json")
	res, err := c.HTTP.Do(r)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	data, err := io.ReadAll(io.LimitReader(res.Body, 8<<20))
	if err != nil {
		return nil, err
	}
	if res.StatusCode >= 300 {
		return nil, fmt.Errorf("control API %d: %s", res.StatusCode, data)
	}
	if !json.Valid(data) {
		return nil, fmt.Errorf("invalid API JSON")
	}
	return data, nil
}
