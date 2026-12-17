// Command provider answers the isolated Copilot's OpenAI chat requests.
// A turn is scripted by words in the last user message, so the same pane
// can show a retry, a question and a long tool call on demand.
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

type object = map[string]any

type request struct {
	Stream   bool
	Messages []struct {
		Role    string
		Content json.RawMessage
	}
	Tools []struct{ Function function }
}

type function struct {
	Name       string
	Parameters struct {
		Required   []string
		Properties map[string]struct {
			Type any
			Enum []any
		}
	}
}

type provider struct {
	wait, text time.Duration
	nap, tools int
	log        *log.Logger
	mu         sync.Mutex
	retries    map[string]int
}

func main() {
	if len(os.Args) != 2 {
		log.Fatal("usage: provider D")
	}
	d := os.Args[1]
	f, err := os.OpenFile(filepath.Join(d, "provider.log"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0600)
	if err != nil {
		log.Fatal(err)
	}
	p := &provider{
		wait: seconds("MOCK_WAIT", 5), text: seconds("MOCK_TEXT", 8),
		nap: count("MOCK_NAP", 15), tools: count("MOCK_TOOLS", 2),
		log:     log.New(f, "", log.Ltime|log.Lmicroseconds),
		retries: make(map[string]int),
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		log.Fatal(err)
	}
	port := fmt.Sprintln(ln.Addr().(*net.TCPAddr).Port)
	if err := os.WriteFile(filepath.Join(d, "provider.port"), []byte(port), 0600); err != nil {
		log.Fatal(err)
	}
	log.Fatal(http.Serve(ln, p))
}

func seconds(key string, fallback int) time.Duration {
	if s := os.Getenv(key); s != "" {
		d, err := time.ParseDuration(s + "s")
		if err != nil || d < 0 {
			log.Fatalf("%s needs non-negative seconds", key)
		}
		return d
	}
	return time.Duration(fallback) * time.Second
}

func count(key string, fallback int) int {
	if s := os.Getenv(key); s != "" {
		n, err := strconv.Atoi(s)
		if err != nil || n < 0 {
			log.Fatalf("%s needs a non-negative integer", key)
		}
		return n
	}
	return fallback
}

// Only results since the last user message count towards this turn.
// Copilot sends both plain strings and lists of text and image parts.
func (q request) turn() (string, int) {
	results := 0
	for i := len(q.Messages) - 1; i >= 0; i-- {
		m := q.Messages[i]
		switch m.Role {
		case "tool":
			results++
		case "user":
			var text string
			if json.Unmarshal(m.Content, &text) == nil {
				return text, results
			}
			var parts []struct{ Text string }
			if json.Unmarshal(m.Content, &parts) == nil {
				for _, part := range parts {
					text += part.Text
				}
			}
			return text, results
		}
	}
	return "", results
}

func (p *provider) retry(text string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.retries[text]++
	return p.retries[text] <= 2
}

var usage = object{"prompt_tokens": 100, "completion_tokens": 20, "total_tokens": 120}

func (p *provider) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimRight(r.URL.Path, "/")
	w.Header().Set("Content-Type", "application/json")
	enc := json.NewEncoder(w)
	if r.Method != "POST" || path != "/v1/chat/completions" {
		p.log.Print(r.Method, " ", r.URL.Path)
		if r.Method == "GET" && path == "/v1/models" {
			enc.Encode(object{"object": "list", "data": []object{{"id": "mock-1", "object": "model", "owned_by": "mock"}}})
			return
		}
		w.WriteHeader(http.StatusNotFound)
		enc.Encode(object{"error": object{"message": "unknown path"}})
		return
	}
	var q request
	if err := json.NewDecoder(r.Body).Decode(&q); err != nil {
		p.log.Printf("POST %s: %v", path, err)
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	text, results := q.turn()
	first := len(q.Messages) > 0 && q.Messages[len(q.Messages)-1].Role == "user"
	p.log.Printf("POST %s stream=%t messages=%d tools=%d results=%d", path, q.Stream, len(q.Messages), len(q.Tools), results)
	if first && strings.Contains(text, "RETRY") && p.retry(text) {
		w.Header().Set("Retry-After", "1")
		w.WriteHeader(http.StatusServiceUnavailable)
		enc.Encode(object{"error": object{"message": "stand-in provider: try again", "type": "server_error"}})
		return
	}
	// Title and summary requests should not keep the turn busy.
	if !q.Stream || len(q.Tools) == 0 {
		enc.Encode(object{"id": "chatcmpl-mock", "object": "chat.completion", "created": time.Now().Unix(), "model": "mock-1",
			"choices": []object{{"index": 0, "message": object{"role": "assistant", "content": "ok"}, "finish_reason": "stop"}}, "usage": usage})
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	chunk := func(delta object, finish any) {
		event := object{"id": "chatcmpl-mock", "object": "chat.completion.chunk", "created": time.Now().Unix(), "model": "mock-1",
			"choices": []object{{"index": 0, "delta": delta, "finish_reason": finish}}}
		if finish != nil {
			event["usage"] = usage
		}
		b, _ := json.Marshal(event)
		fmt.Fprintf(w, "data: %s\n\n", b)
		w.(http.Flusher).Flush()
	}
	ctx := r.Context()
	chunk(object{"role": "assistant", "content": ""}, nil)
	if first {
		if !pause(ctx, p.wait) {
			return
		}
		if strings.Contains(text, "THINK") {
			for range 12 {
				chunk(object{"reasoning_content": "Considering the options carefully, one more thought. "}, nil)
				if !pause(ctx, time.Second/2) {
					return
				}
			}
		}
	}
	for i, end := 1, time.Now().Add(p.text); time.Now().Before(end); i++ {
		chunk(object{"content": fmt.Sprintf("Step %d of the plan is going on, a few words more. ", i)}, nil)
		if !pause(ctx, time.Second/2) {
			return
		}
	}
	name, args := p.tool(q, text, results)
	if name != "" {
		b, _ := json.Marshal(args)
		chunk(object{"tool_calls": []object{{"index": 0, "id": fmt.Sprintf("call_%d", results+1), "type": "function",
			"function": object{"name": name, "arguments": ""}}}}, nil)
		chunk(object{"tool_calls": []object{{"index": 0, "function": object{"arguments": string(b)}}}}, nil)
		chunk(object{}, "tool_calls")
	} else {
		chunk(object{"content": "All done."}, nil)
		chunk(object{}, "stop")
	}
	fmt.Fprint(w, "data: [DONE]\n\n")
}

func pause(ctx context.Context, d time.Duration) bool {
	select {
	case <-ctx.Done():
		return false
	case <-time.After(d):
		return true
	}
}

// Use the shell and required arguments advertised by this CLI. The only
// command the stand-in ever supplies is sleep with an integer argument.
func (p *provider) tool(q request, text string, results int) (string, object) {
	var shell, fallback function
	for _, t := range q.Tools {
		f := t.Function
		switch f.Name {
		case "ask_user":
			if results == 0 && strings.Contains(text, "ASK") {
				return f.Name, object{"message": "Which colour should it be?", "requestedSchema": object{
					"type": "object", "properties": object{"colour": object{"type": "string", "title": "Colour", "enum": []string{"red", "blue"}}},
					"required": []string{"colour"}}}
			}
		case "bash", "shell", "run_shell", "run_in_terminal", "powershell":
			if shell.Name == "" {
				shell = f
			}
		default:
			if fallback.Name == "" && (strings.Contains(f.Name, "bash") || strings.Contains(f.Name, "shell")) {
				fallback = f
			}
		}
	}
	if shell.Name == "" {
		shell = fallback
	}
	if shell.Name == "" || results >= p.tools || !strings.Contains(text, "LONG") {
		return "", nil
	}
	args := object{"command": fmt.Sprintf("sleep %d", p.nap)}
	for _, key := range shell.Parameters.Required {
		prop := shell.Parameters.Properties[key]
		switch {
		case key == "command":
			continue
		case key == "description":
			args[key] = "wait for a while"
		case len(prop.Enum) > 0:
			args[key] = prop.Enum[0]
		case prop.Type == "integer" || prop.Type == "number":
			args[key] = 30
		case prop.Type == "boolean":
			args[key] = false
		default:
			args[key] = ""
		}
	}
	return shell.Name, args
}
