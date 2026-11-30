package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestOpenCodePermissionPrompt(t *testing.T) {
	got := openCodePermissionPrompt(&openCodePermission{
		Message:   "Run this command?",
		Resources: []string{"printf hello"},
	})
	want := &Prompt{
		Question: "Run this command?\nprintf hello",
		Options: []Option{
			{Key: "once", Label: "Allow once"},
			{Key: "always", Label: "Always allow"},
			{Key: "reject", Label: "Reject"},
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("openCodePermissionPrompt() = %#v, want %#v", got, want)
	}
}

func TestOpenCodeForms(t *testing.T) {
	form := &openCodeForm{Title: "Deployment", Fields: []openCodeFormField{{
		Key: "target", Type: "string", Title: "Choose a target", Description: "Where to deploy?",
		Options: []openCodeFormOption{{Value: "prod", Label: "Production"}, {Value: "stage", Label: "Staging"}},
	}}}
	prompt, key, fieldType := openCodeFormPrompt(form)
	if key != "target" || fieldType != "string" || prompt.Question != "Choose a target\nWhere to deploy?" || len(prompt.Options) != 2 || prompt.Options[0].Key != "prod" {
		t.Fatalf("openCodeFormPrompt() = %#v, %q, %q", prompt, key, fieldType)
	}
	if unsupported, _, _ := openCodeFormPrompt(&openCodeForm{Fields: []openCodeFormField{{Key: "a", Type: "string"}, {Key: "b", Type: "string"}}}); unsupported != nil {
		t.Fatalf("multi-field form prompt = %#v, want unsupported", unsupported)
	}
	for _, tc := range []struct {
		typeName string
		input    string
		want     any
	}{
		{"boolean", "true", true},
		{"integer", "42", int64(42)},
		{"number", "1.5", 1.5},
		{"string", "hello", "hello"},
	} {
		got, err := formValue(tc.typeName, tc.input)
		if err != nil || got != tc.want {
			t.Errorf("formValue(%q, %q) = %#v, %v; want %#v", tc.typeName, tc.input, got, err, tc.want)
		}
	}
}

func TestOpenCodeServiceOnlyAllowsLoopback(t *testing.T) {
	state := t.TempDir()
	t.Setenv("XDG_STATE_HOME", state)
	path, err := openCodeServiceConfigPath()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		url  string
		want bool
	}{
		{"http://127.0.0.1:1234", true},
		{"http://localhost:1234", true},
		{"http://0.0.0.0:1234", true},
		{"http://192.0.2.1:1234", false},
	} {
		data, _ := json.Marshal(openCodeService{URL: tc.url, Password: "test"})
		if err := os.WriteFile(path, data, 0o600); err != nil {
			t.Fatal(err)
		}
		_, err := loadOpenCodeService()
		if (err == nil) != tc.want {
			t.Errorf("loadOpenCodeService(%q) error = %v, want success %t", tc.url, err, tc.want)
		}
	}
}

func TestOpenCodeAPIRequests(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, pass, ok := r.BasicAuth()
		if !ok || user != "opencode" || pass != "secret" {
			t.Errorf("BasicAuth() = %q, %q, %t", user, pass, ok)
		}
		switch r.Method + " " + r.URL.Path {
		case "GET /api/session/ses_123/permission":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"data":[{"id":"perm_1","sessionID":"ses_123","action":"shell","message":"Run?"}]}`))
		case "POST /api/session/ses_123/permission/perm_1/reply":
			var body map[string]string
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Error(err)
			}
			if body["decision"] != "once" {
				t.Errorf("permission body = %#v", body)
			}
		case "POST /api/session/ses_123/prompt":
			var body map[string]string
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Error(err)
			}
			if body["text"] != "continue" {
				t.Errorf("prompt body = %#v", body)
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	client := &openCodeClient{baseURL: server.URL, password: "secret", http: server.Client()}

	var requests []openCodePermission
	if err := client.get(context.Background(), "/api/session/ses_123/permission", &requests); err != nil {
		t.Fatal(err)
	}
	if len(requests) != 1 || requests[0].ID != "perm_1" {
		t.Fatalf("permission requests = %#v", requests)
	}

	if err := client.post(context.Background(), "/api/session/ses_123/permission/perm_1/reply", map[string]string{"decision": "once"}); err != nil {
		t.Fatal(err)
	}
	if err := client.post(context.Background(), "/api/session/ses_123/prompt", map[string]string{"text": "continue"}); err != nil {
		t.Fatal(err)
	}
}

func TestNormalizeAgentState(t *testing.T) {
	for in, want := range map[string]string{"waiting": "blocked", "finished": "done", "failed": "error", "working": "working"} {
		if got := normalizeAgentState(in); got != want {
			t.Errorf("normalizeAgentState(%q) = %q, want %q", in, got, want)
		}
	}
}
