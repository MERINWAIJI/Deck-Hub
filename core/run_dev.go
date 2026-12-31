//go:build dev

package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"sync"
)

// run shows the window's page, from the folder $UI, in a browser at
// 127.0.0.1:8765, to work on it: go run -tags dev . -demo
func run(c *core) {
	var mu sync.Mutex
	subs := map[chan []byte]bool{}
	c.emit = func(event string, data any) {
		b, _ := json.Marshal(reply{Event: event, Data: data})
		mu.Lock()
		defer mu.Unlock()
		for s := range subs {
			select {
			case s <- b:
			default:
			}
		}
	}
	c.start()
	http.Handle("/", http.FileServer(http.Dir(os.Getenv("UI"))))
	http.HandleFunc("/call", func(w http.ResponseWriter, r *http.Request) {
		var q request
		json.NewDecoder(r.Body).Decode(&q)
		json.NewEncoder(w).Encode(c.answer(q))
	})
	http.HandleFunc("/events", func(w http.ResponseWriter, r *http.Request) {
		s := make(chan []byte, 50)
		mu.Lock()
		subs[s] = true
		mu.Unlock()
		defer func() { mu.Lock(); delete(subs, s); mu.Unlock() }()
		w.Header().Set("Content-Type", "text/event-stream")
		w.(http.Flusher).Flush()
		for {
			select {
			case b := <-s:
				fmt.Fprintf(w, "data: %s\n\n", b)
				w.(http.Flusher).Flush()
			case <-r.Context().Done():
				return
			}
		}
	})
	fmt.Println(http.ListenAndServe("127.0.0.1:8765", nil))
}
