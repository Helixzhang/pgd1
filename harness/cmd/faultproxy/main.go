package main

import (
	"bytes"
	"flag"
	"io"
	"log"
	"net/http"
	"os"
	"strings"
	"sync/atomic"
)

// Fault proxy for F13: forward every request, but drop the response of the
// first INSERT after the upstream committed it. The client sees a network
// error while the row exists, which is exactly the "lost commit" case.
func main() {
	listen := flag.String("listen", "127.0.0.1:8790", "listen address")
	upstream := flag.String("upstream", "http://127.0.0.1:8787", "upstream base URL")
	dropFirstWrite := flag.Bool("drop-first-write", true, "drop the first matching write response after commit")
	match := flag.String("match", "INTO appointments", "only statements containing this substring are droppable")
	flag.Parse()

	var fired atomic.Bool
	// Honor the ambient proxy env: the upstream may only be reachable through it.
	client := &http.Client{Transport: &http.Transport{DisableKeepAlives: true, Proxy: http.ProxyFromEnvironment}}

	http.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		req, err := http.NewRequestWithContext(r.Context(), r.Method, *upstream+r.URL.RequestURI(), bytes.NewReader(body))
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		req.Header = r.Header.Clone()
		resp, err := client.Do(req)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		defer resp.Body.Close()
		payload, _ := io.ReadAll(resp.Body)

		write := bytes.Contains(bytes.ToUpper(body), []byte(strings.ToUpper(*match)))
		if *dropFirstWrite && write && fired.CompareAndSwap(false, true) {
			log.Printf("fault: dropped response for %s %s (upstream status %d)", r.Method, r.URL.Path, resp.StatusCode)
			panic(http.ErrAbortHandler)
		}
		for k, vs := range resp.Header {
			for _, v := range vs {
				w.Header().Add(k, v)
			}
		}
		w.WriteHeader(resp.StatusCode)
		_, _ = w.Write(payload)
	})

	addr := *listen
	log.Printf("fault proxy listening on %s -> %s", addr, *upstream)
	if err := http.ListenAndServe(addr, nil); err != nil {
		log.Fatal(err)
		os.Exit(1)
	}
}
