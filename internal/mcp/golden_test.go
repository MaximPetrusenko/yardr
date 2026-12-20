package mcp_test

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"yardr.dev/yardr/internal/mcp"
)

func TestToolTitlesAndHints(t *testing.T) {
	t.Parallel()
	readOnly := map[string]bool{
		mcp.ToolWhatIsHappening: true,
		mcp.ToolWhatWaitsForMe:  true,
		mcp.ToolWaitUntil:       true,
		mcp.ToolReadMyMail:      true,
	}
	for _, tool := range mcp.Tools() {
		if tool.Title == "" {
			t.Errorf("%s has no title", tool.Name)
		}
		if readOnly[tool.Name] {
			if !tool.Annotations.ReadOnlyHint {
				t.Errorf("%s is not read-only", tool.Name)
			}
			if tool.Annotations.DestructiveHint {
				t.Errorf("%s is marked destructive", tool.Name)
			}
			continue
		}
		if tool.Annotations.ReadOnlyHint {
			t.Errorf("%s is marked read-only", tool.Name)
		}
		if !tool.Annotations.DestructiveHint {
			t.Errorf("%s is not marked destructive", tool.Name)
		}
	}
}

func TestFileTools(t *testing.T) {
	t.Parallel()
	type schema struct {
		Type       string
		Const      string
		File       map[string]any `json:"x-mcp-file"`
		Properties map[string]schema
		Required   []string
		Items      *schema
	}
	text := make(map[string]mcp.ToolDef)
	for _, tool := range mcp.Tools() {
		text[tool.Name] = tool
	}
	tools := mcp.FileTools()
	names := []string{mcp.ToolAskForSomething, mcp.ToolAddNote, mcp.ToolReplyToMail}
	if len(tools) != len(names) {
		t.Fatalf("got %d file tools, want %v", len(tools), names)
	}
	for i, tool := range tools {
		if tool.Name != names[i] {
			t.Fatalf("file tool %d = %q, want %q", i, tool.Name, names[i])
		}
		plain := text[tool.Name]
		var input schema
		if err := json.Unmarshal(tool.InputSchema, &input); err != nil {
			t.Fatal(err)
		}
		files := input.Properties["files"]
		item := files.Items
		if files.Type != "array" || item == nil || item.Type != "object" || item.File == nil {
			t.Fatalf("%s lacks an array of x-mcp-file objects: %s", tool.Name, tool.InputSchema)
		}
		for field, kind := range map[string]string{"id": "string", "mimeType": "string", "size": "integer", "digest": "object"} {
			if !slices.Contains(item.Required, field) || item.Properties[field].Type != kind {
				t.Errorf("%s file needs a required %s of type %s", tool.Name, field, kind)
			}
		}
		if item.Properties["name"].Type != "string" || slices.Contains(item.Required, "name") {
			t.Errorf("%s file needs an optional name", tool.Name)
		}
		digest := item.Properties["digest"]
		if digest.Properties["algorithm"].Const != "sha-256" || digest.Properties["value"].Type != "string" ||
			!slices.Contains(digest.Required, "algorithm") || !slices.Contains(digest.Required, "value") {
			t.Errorf("%s file needs a SHA-256 digest, got %+v", tool.Name, digest)
		}

		// Compare the whole schemas, including fields the checks above omit.
		var got, want map[string]any
		if err := json.Unmarshal(tool.InputSchema, &got); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(plain.InputSchema, &want); err != nil {
			t.Fatal(err)
		}
		delete(got["properties"].(map[string]any), "files")
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s input differs beyond files: got %v, want %v", tool.Name, got, want)
		}
		tool.InputSchema = plain.InputSchema
		if !reflect.DeepEqual(tool, plain) {
			t.Errorf("%s changed outside its input schema", tool.Name)
		}
	}
}

// dumpGolden names a directory to write the edge's MCP golden into (the
// contract's tools and words, as the router's testdata holds them) instead
// of running the tests. Regenerating the golden is one command against a
// yardr checkout at the pin:
//
//	go test ./internal/mcp -run XXX -args -dump-golden <dir>
//
// The router pins the generating commit in mcpcontract.go. Clients
// without uploads still get the original tools and words byte for byte.
var dumpGolden = flag.String("dump-golden", "", "write mcp-tools.json, mcp-words.json and mcp-file-tools.json to `dir` and exit without running tests")

func TestMain(m *testing.M) {
	flag.Parse()
	if *dumpGolden != "" {
		os.Exit(dumpGoldens(*dumpGolden))
	}
	os.Exit(m.Run())
}

// The router serves the contract as bytes, including the tab indentation
// and final newline.
func dumpGoldens(dir string) int {
	words := map[string]any{
		"instructions":   mcp.Instructions,
		"floor_version":  mcp.FloorVersion,
		"floor_message":  mcp.FloorMessage,
		"default_wait_s": int(mcp.DefaultWait.Seconds()),
		"short_wait_s":   int(mcp.ShortWait.Seconds()),
	}
	for _, file := range []struct {
		name  string
		value any
	}{
		{"mcp-tools.json", mcp.Tools()},
		{"mcp-words.json", words},
		{"mcp-file-tools.json", mcp.FileTools()},
	} {
		data, err := json.MarshalIndent(file.value, "", "\t")
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		if err := os.WriteFile(filepath.Join(dir, file.name), append(data, '\n'), 0o644); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
	}
	return 0
}
