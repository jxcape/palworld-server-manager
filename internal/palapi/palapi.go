// Package palapi is a minimal client for the Palworld dedicated server's
// built-in REST API (RESTAPIEnabled=True, port RESTAPIPort, HTTP Basic auth
// with user "admin" and the server's AdminPassword).
package palapi

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"time"
)

// Client talks to one local Palworld server's REST API.
type Client struct {
	base     string
	password string
	http     *http.Client
}

// New returns a client for the REST API listening on 127.0.0.1:port.
func New(port, adminPassword string) *Client {
	return &Client{
		base:     "http://127.0.0.1:" + port,
		password: adminPassword,
		// Save on a large world can take a while; everything else is instant.
		http: &http.Client{Timeout: 60 * time.Second},
	}
}

func (c *Client) do(method, path string, body any) (*http.Response, error) {
	var r *bytes.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		r = bytes.NewReader(b)
	} else {
		r = bytes.NewReader(nil)
	}
	req, err := http.NewRequest(method, c.base+path, r)
	if err != nil {
		return nil, err
	}
	req.SetBasicAuth("admin", c.password)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, fmt.Errorf("%s %s: %s", method, path, resp.Status)
	}
	return resp, nil
}

// Players returns the names of currently connected players.
func (c *Client) Players() ([]string, error) {
	resp, err := c.do(http.MethodGet, "/v1/api/players", nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	var body struct {
		Players []struct {
			Name string `json:"name"`
		} `json:"players"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return nil, err
	}
	names := make([]string, len(body.Players))
	for i, p := range body.Players {
		names[i] = p.Name
	}
	return names, nil
}

// Save asks the server to write the world to disk.
func (c *Client) Save() error {
	resp, err := c.do(http.MethodPost, "/v1/api/save", nil)
	if err != nil {
		return err
	}
	resp.Body.Close()
	return nil
}

// Shutdown asks the server to save and exit after waitSeconds, showing msg to
// any connected players.
func (c *Client) Shutdown(waitSeconds int, msg string) error {
	resp, err := c.do(http.MethodPost, "/v1/api/shutdown", map[string]any{
		"waittime": waitSeconds,
		"message":  msg,
	})
	if err != nil {
		return err
	}
	resp.Body.Close()
	return nil
}
