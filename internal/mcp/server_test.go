package mcp

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func responseText(t *testing.T, result map[string]any) string {
	t.Helper()
	content, ok := result["content"].([]any)
	if !ok || len(content) == 0 {
		t.Fatalf("missing content in result: %#v", result)
	}
	item, _ := content[0].(map[string]any)
	text, _ := item["text"].(string)
	return text
}

func TestServerMCPFlow(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	input := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2024-11-05","capabilities":{},"clientInfo":{"name":"test","version":"1.0"}}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":3,"method":"ping"}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"add_profile","arguments":{"name":"work_bot","git_name":"alice","email":"alice@example.com","pat":"ghp_secret_test_token"}}}`,
		`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"list_profiles","arguments":{}}}`,
		`{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"set_pat","arguments":{"profile":"work_bot","token":"ghp_rotated_secret_token"}}}`,
		`{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"doctor","arguments":{}}}`,
		`{"jsonrpc":"2.0","id":8,"method":"tools/call","params":{"name":"add_profile","arguments":{"name":"bad-name"}}}`,
		`{"jsonrpc":"2.0","id":9,"method":"bogus/method"}`,
	}, "\n") + "\n"

	var out strings.Builder
	server := NewServer("2.1.0")
	if err := server.Serve(strings.NewReader(input), &out); err != nil {
		t.Fatalf("Serve: %v", err)
	}
	if strings.Contains(out.String(), "ghp_secret_test_token") || strings.Contains(out.String(), "ghp_rotated_secret_token") {
		t.Fatalf("PAT leaked in MCP output:\n%s", out.String())
	}

	responses := map[int]map[string]any{}
	for _, line := range strings.Split(strings.TrimSpace(out.String()), "\n") {
		var msg map[string]any
		if err := json.Unmarshal([]byte(line), &msg); err != nil {
			t.Fatalf("invalid response line %q: %v", line, err)
		}
		id, ok := msg["id"].(float64)
		if !ok {
			t.Fatalf("response missing id: %#v", msg)
		}
		responses[int(id)] = msg
	}
	if len(responses) != 9 {
		t.Fatalf("got %d responses, want 9", len(responses))
	}

	initResult := responses[1]["result"].(map[string]any)
	if initResult["protocolVersion"] != "2024-11-05" {
		t.Fatalf("protocolVersion = %v", initResult["protocolVersion"])
	}
	info := initResult["serverInfo"].(map[string]any)
	if info["name"] != "gascli" || info["version"] != "2.1.0" {
		t.Fatalf("serverInfo = %#v", info)
	}

	toolsResult := responses[2]["result"].(map[string]any)
	toolsList := toolsResult["tools"].([]any)
	if len(toolsList) < 10 {
		t.Fatalf("expected tool definitions, got %d", len(toolsList))
	}
	foundListProfiles := false
	for _, raw := range toolsList {
		tool := raw.(map[string]any)
		if tool["name"] == "list_profiles" {
			foundListProfiles = true
			if tool["inputSchema"] == nil {
				t.Fatal("list_profiles missing inputSchema")
			}
		}
	}
	if !foundListProfiles {
		t.Fatal("tools/list missing list_profiles")
	}

	if responses[3]["result"] == nil {
		t.Fatalf("ping result missing: %#v", responses[3])
	}

	addResult := responses[4]["result"].(map[string]any)
	if addResult["isError"] == true {
		t.Fatalf("add_profile failed: %s", responseText(t, addResult))
	}
	if _, err := os.Stat(filepath.Join(home, ".gascli", "config.json")); err != nil {
		t.Fatalf("config not created: %v", err)
	}

	listResult := responses[5]["result"].(map[string]any)
	listText := responseText(t, listResult)
	if !strings.Contains(listText, `"name": "work_bot"`) || !strings.Contains(listText, `"has_pat": true`) {
		t.Fatalf("list_profiles output unexpected:\n%s", listText)
	}

	setResult := responses[6]["result"].(map[string]any)
	if setResult["isError"] == true {
		t.Fatalf("set_pat failed: %s", responseText(t, setResult))
	}
	// Verify rotated PAT was written to the credentials file.
	credFiles, _ := filepath.Glob(filepath.Join(home, ".config", "git", "credentials", "*.git-credentials"))
	if len(credFiles) != 1 {
		t.Fatalf("expected one credentials file, got %v", credFiles)
	}
	credData, _ := os.ReadFile(credFiles[0])
	if !strings.Contains(string(credData), "ghp_rotated_secret_token") {
		t.Fatal("rotated PAT was not written to credentials file")
	}

	doctorResult := responses[7]["result"].(map[string]any)
	doctorText := responseText(t, doctorResult)
	if !strings.Contains(doctorText, "Summary:") {
		t.Fatalf("doctor output unexpected:\n%s", doctorText)
	}

	badAdd := responses[8]["result"].(map[string]any)
	if badAdd["isError"] != true {
		t.Fatalf("invalid profile name should return isError: %#v", badAdd)
	}

	errObj := responses[9]["error"].(map[string]any)
	if int(errObj["code"].(float64)) != -32601 {
		t.Fatalf("unknown method error = %#v", errObj)
	}
}

func TestServerParseError(t *testing.T) {
	var out strings.Builder
	server := NewServer("2.1.0")
	if err := server.Serve(strings.NewReader("not-json\n"), &out); err != nil {
		t.Fatalf("Serve: %v", err)
	}
	var msg map[string]any
	if err := json.Unmarshal([]byte(strings.TrimSpace(out.String())), &msg); err != nil {
		t.Fatalf("invalid error response: %v", err)
	}
	errObj := msg["error"].(map[string]any)
	if int(errObj["code"].(float64)) != -32700 {
		t.Fatalf("parse error code = %v", errObj["code"])
	}
}
