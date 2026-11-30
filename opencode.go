package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

type openCodeService struct {
	URL      string `json:"url"`
	Password string `json:"password"`
}

type openCodePermission struct {
	ID        string   `json:"id"`
	SessionID string   `json:"sessionID"`
	Action    string   `json:"action"`
	Resources []string `json:"resources"`
	Message   string   `json:"message"`
}

type openCodeForm struct {
	ID     string              `json:"id"`
	Title  string              `json:"title"`
	Fields []openCodeFormField `json:"fields"`
}

type openCodeFormField struct {
	Key         string               `json:"key"`
	Type        string               `json:"type"`
	Title       string               `json:"title"`
	Description string               `json:"description"`
	Options     []openCodeFormOption `json:"options"`
}

type openCodeFormOption struct {
	Value       string `json:"value"`
	Label       string `json:"label"`
	Description string `json:"description"`
}

func openCodeServiceConfigPath() (string, error) {
	state := os.Getenv("XDG_STATE_HOME")
	if state == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		state = filepath.Join(home, ".local", "state")
	}
	return filepath.Join(state, "opencode", "service.json"), nil
}

func loadOpenCodeService() (*openCodeClient, error) {
	path, err := openCodeServiceConfigPath()
	if err != nil {
		return nil, err
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var service openCodeService
	if err := json.Unmarshal(b, &service); err != nil {
		return nil, err
	}
	u, err := url.Parse(service.URL)
	if err != nil || u.Hostname() == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return nil, errors.New("invalid OpenCode service URL")
	}
	ip := net.ParseIP(u.Hostname())
	if ip != nil && ip.IsUnspecified() {
		host := "127.0.0.1"
		if u.Port() != "" {
			u.Host = net.JoinHostPort(host, u.Port())
		} else {
			u.Host = host
		}
	} else if u.Hostname() != "localhost" && (ip == nil || !ip.IsLoopback()) {
		return nil, errors.New("OpenCode service URL is not loopback")
	}
	if service.Password == "" {
		return nil, errors.New("OpenCode service password is missing")
	}
	return &openCodeClient{
		baseURL:  strings.TrimRight(u.String(), "/"),
		password: service.Password,
		http:     &http.Client{Timeout: 5 * time.Second},
	}, nil
}

type openCodeClient struct {
	baseURL  string
	password string
	http     *http.Client
}

func (c *openCodeClient) request(ctx context.Context, method, path string, body any) (*http.Response, error) {
	var r *strings.Reader
	if body == nil {
		r = strings.NewReader("")
	} else {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		r = strings.NewReader(string(b))
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, r)
	if err != nil {
		return nil, err
	}
	req.SetBasicAuth("opencode", c.password)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	return c.http.Do(req)
}

func (c *openCodeClient) get(ctx context.Context, path string, target any) error {
	resp, err := c.request(ctx, http.MethodGet, path, nil)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("OpenCode API returned %s", resp.Status)
	}
	var raw json.RawMessage
	if err := json.NewDecoder(resp.Body).Decode(&raw); err != nil {
		return err
	}
	var envelope struct {
		Data json.RawMessage `json:"data"`
	}
	if json.Unmarshal(raw, &envelope) == nil && len(envelope.Data) > 0 {
		raw = envelope.Data
	}
	return json.Unmarshal(raw, target)
}

func (c *openCodeClient) post(ctx context.Context, path string, body any) error {
	resp, err := c.request(ctx, http.MethodPost, path, body)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("OpenCode API returned %s", resp.Status)
	}
	return nil
}

func pendingOpenCodePermission(ctx context.Context, sessionID string) (*openCodePermission, error) {
	client, err := loadOpenCodeService()
	if err != nil {
		return nil, err
	}
	var requests []openCodePermission
	path := "/api/session/" + url.PathEscape(sessionID) + "/permission"
	if err := client.get(ctx, path, &requests); err != nil {
		return nil, err
	}
	if len(requests) == 0 {
		return nil, nil
	}
	return &requests[0], nil
}

func openCodePermissionPrompt(request *openCodePermission) *Prompt {
	question := request.Message
	if question == "" {
		question = request.Action
	}
	if len(request.Resources) > 0 {
		question += "\n" + strings.Join(request.Resources, "\n")
	}
	return &Prompt{
		Question: question,
		Options: []Option{
			{Key: "once", Label: "Allow once"},
			{Key: "always", Label: "Always allow"},
			{Key: "reject", Label: "Reject"},
		},
	}
}

func replyOpenCodePermission(ctx context.Context, sessionID, requestID, decision string) error {
	if decision != "once" && decision != "always" && decision != "reject" {
		return errors.New("invalid OpenCode permission decision")
	}
	client, err := loadOpenCodeService()
	if err != nil {
		return err
	}
	path := "/api/session/" + url.PathEscape(sessionID) + "/permission/" + url.PathEscape(requestID) + "/reply"
	return client.post(ctx, path, map[string]string{"decision": decision})
}

func promptOpenCodeSession(ctx context.Context, sessionID, text string) error {
	client, err := loadOpenCodeService()
	if err != nil {
		return err
	}
	path := "/api/session/" + url.PathEscape(sessionID) + "/prompt"
	return client.post(ctx, path, map[string]string{"text": text})
}

func pendingOpenCodeForm(ctx context.Context, sessionID string) (*openCodeForm, error) {
	client, err := loadOpenCodeService()
	if err != nil {
		return nil, err
	}
	var forms []openCodeForm
	path := "/api/session/" + url.PathEscape(sessionID) + "/form"
	if err := client.get(ctx, path, &forms); err != nil {
		return nil, err
	}
	if len(forms) == 0 {
		return nil, nil
	}
	return &forms[0], nil
}

func openCodeFormPrompt(form *openCodeForm) (*Prompt, string, string) {
	if len(form.Fields) != 1 {
		return nil, "", ""
	}
	field := form.Fields[0]
	question := firstNonEmpty(field.Title, form.Title)
	if field.Description != "" {
		question += "\n" + field.Description
	}
	prompt := &Prompt{Question: question}
	switch field.Type {
	case "string":
		for _, option := range field.Options {
			prompt.Options = append(prompt.Options, Option{Key: option.Value, Label: option.Label, Detail: option.Description})
		}
	case "boolean":
		prompt.Options = []Option{{Key: "true", Label: "Yes"}, {Key: "false", Label: "No"}}
	case "number", "integer":
	default:
		return nil, "", ""
	}
	return prompt, field.Key, field.Type
}

func replyOpenCodeForm(ctx context.Context, sessionID, formID, key, fieldType, value string) error {
	answer, err := formValue(fieldType, value)
	if err != nil {
		return err
	}
	client, err := loadOpenCodeService()
	if err != nil {
		return err
	}
	path := "/api/session/" + url.PathEscape(sessionID) + "/form/" + url.PathEscape(formID) + "/reply"
	return client.post(ctx, path, map[string]any{"answer": map[string]any{key: answer}})
}

func formValue(fieldType, value string) (any, error) {
	switch fieldType {
	case "boolean":
		if value == "true" {
			return true, nil
		}
		if value == "false" {
			return false, nil
		}
		return nil, errors.New("invalid OpenCode boolean answer")
	case "number":
		return strconv.ParseFloat(value, 64)
	case "integer":
		return strconv.ParseInt(value, 10, 64)
	default:
		return value, nil
	}
}

func watchOpenCode(ctx context.Context, changed chan<- struct{}) {
	for ctx.Err() == nil {
		client, err := loadOpenCodeService()
		if err != nil {
			if !waitOpenCode(ctx, 10*time.Second) {
				return
			}
			continue
		}
		client.http = &http.Client{}
		path := "/api/event?types=session.status&types=session.idle&types=session.execution.started&types=session.execution.succeeded&types=session.execution.failed&types=session.execution.interrupted&types=permission.asked&types=permission.replied&types=form.created&types=form.replied&types=form.cancelled"
		resp, err := client.request(ctx, http.MethodGet, path, nil)
		if err == nil && resp.StatusCode >= 200 && resp.StatusCode < 300 {
			scanner := bufio.NewScanner(resp.Body)
			scanner.Buffer(make([]byte, 4096), 1<<20)
			for scanner.Scan() {
				line := strings.TrimSpace(strings.TrimPrefix(scanner.Text(), "data:"))
				if line == "" {
					continue
				}
				var event struct {
					Type string `json:"type"`
				}
				if json.Unmarshal([]byte(line), &event) == nil && (strings.HasPrefix(event.Type, "session.") || event.Type == "permission.asked" || event.Type == "permission.replied" || strings.HasPrefix(event.Type, "form.")) {
					select {
					case changed <- struct{}{}:
					default:
					}
				}
			}
			resp.Body.Close()
		} else if resp != nil {
			resp.Body.Close()
		}
		if !waitOpenCode(ctx, 3*time.Second) {
			return
		}
	}
}

func waitOpenCode(ctx context.Context, duration time.Duration) bool {
	t := time.NewTimer(duration)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}
