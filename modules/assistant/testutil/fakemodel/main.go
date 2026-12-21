// Command fakemodel serves scripted chat answers behind an
// OpenAI-compatible HTTP endpoint, for live checks of the assistant's
// streaming client without a real provider key.
//
//	go run ./testutil/fakemodel -scenario scenario.json -addr 127.0.0.1:0
//
// The scenario file is either one {"pattern","answer"} object (plus an
// optional "default") or an array of such objects. The first entry whose
// pattern appears in the last user message answers; otherwise default (or
// a 404 when no default is set). The listening address is printed to
// stdout so scripts can capture the random port.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"strings"
)

type entry struct {
	Pattern string `json:"pattern"`
	Answer  string `json:"answer"`
}

type scenarioFile struct {
	Pattern string `json:"pattern"`
	Answer  string `json:"answer"`
	Default string `json:"default"`
	Entries []entry
}

type chatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type chatRequest struct {
	Messages []chatMessage `json:"messages"`
	Stream   bool          `json:"stream"`
}

func loadScenario(path string) scenarioFile {
	raw, err := os.ReadFile(path)
	if err != nil {
		log.Fatalf("fakemodel: read scenario: %v", err)
	}
	var entries []entry
	if err := json.Unmarshal(raw, &entries); err == nil {
		return scenarioFile{Entries: entries}
	}
	var single scenarioFile
	if err := json.Unmarshal(raw, &single); err != nil {
		log.Fatalf("fakemodel: parse scenario: %v", err)
	}
	if single.Pattern != "" || single.Answer != "" {
		single.Entries = []entry{{Pattern: single.Pattern, Answer: single.Answer}}
	}
	return single
}

func answerFor(scenario scenarioFile, messages []chatMessage) (string, bool) {
	last := ""
	for _, message := range messages {
		if message.Role == "user" {
			last = message.Content
		}
	}
	for _, item := range scenario.Entries {
		if item.Pattern != "" && strings.Contains(last, item.Pattern) {
			return item.Answer, true
		}
	}
	if scenario.Default != "" {
		return scenario.Default, true
	}
	return "", false
}

func writeChunk(w http.ResponseWriter, content string) {
	payload := map[string]any{
		"id":      "chatcmpl-fake",
		"object":  "chat.completion.chunk",
		"choices": []any{map[string]any{"index": 0, "delta": map[string]any{"content": content}}},
	}
	raw, _ := json.Marshal(payload)
	_, _ = fmt.Fprintf(w, "data: %s\n\n", raw)
}

func handler(scenario scenarioFile) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/chat/completions" {
			http.NotFound(w, r)
			return
		}
		var request chatRequest
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		answer, ok := answerFor(scenario, request.Messages)
		if !ok {
			http.Error(w, "no scenario entry matched", http.StatusNotFound)
			return
		}
		if request.Stream {
			w.Header().Set("Content-Type", "text/event-stream")
			half := len(answer) / 2
			writeChunk(w, answer[:half])
			writeChunk(w, answer[half:])
			usage := map[string]any{
				"id":      "chatcmpl-fake",
				"object":  "chat.completion.chunk",
				"choices": []any{},
				"usage":   map[string]any{"prompt_tokens": 3, "completion_tokens": 4, "total_tokens": 7},
			}
			raw, _ := json.Marshal(usage)
			_, _ = fmt.Fprintf(w, "data: %s\n\ndata: [DONE]\n\n", raw)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		response := map[string]any{
			"choices": []any{map[string]any{
				"index":         0,
				"message":       map[string]any{"role": "assistant", "content": answer},
				"finish_reason": "stop",
			}},
			"usage": map[string]any{"prompt_tokens": 3, "completion_tokens": 4, "total_tokens": 7},
		}
		_ = json.NewEncoder(w).Encode(response)
	})
}

func main() {
	scenarioPath := flag.String("scenario", "", "path to the scenario JSON file")
	addr := flag.String("addr", "127.0.0.1:0", "listen address")
	flag.Parse()
	if *scenarioPath == "" {
		log.Fatalf("fakemodel: -scenario is required")
	}
	scenario := loadScenario(*scenarioPath)
	listener, err := net.Listen("tcp", *addr)
	if err != nil {
		log.Fatalf("fakemodel: listen: %v", err)
	}
	fmt.Printf("listening on %s\n", listener.Addr().String())
	if err := http.Serve(listener, handler(scenario)); err != nil {
		log.Fatalf("fakemodel: serve: %v", err)
	}
}
