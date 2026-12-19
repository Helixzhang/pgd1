// Minimal appointment service for the T3 container link: it speaks HTTP to
// http://d1.internal, which the Worker intercepts and serves from a D1 binding.
package main

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"strings"
	"time"
)

var (
	d1URL    = envOr("D1_URL", "http://d1.internal")
	appToken = os.Getenv("APP_TOKEN")
	bootID   = newBootID()
)

func envOr(k, d string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return d
}

func newBootID() string {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		return fmt.Sprintf("boot-%d", time.Now().UnixNano())
	}
	return "boot-" + hex.EncodeToString(b)
}

type qRequest struct {
	SQL    string `json:"sql"`
	Params []any  `json:"params"`
}

type qResponse struct {
	Rows    []map[string]any `json:"rows"`
	Changes int64            `json:"changes"`
}

func query(sqlText string, params ...any) (*qResponse, error) {
	body, err := json.Marshal(qRequest{SQL: sqlText, Params: params})
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequest(http.MethodPost, d1URL+"/query", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("content-type", "application/json")
	req.Header.Set("x-container-token", appToken)
	client := &http.Client{Timeout: 20 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	payload, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("gateway status %d: %.300s", resp.StatusCode, payload)
	}
	var out qResponse
	if err := json.Unmarshal(payload, &out); err != nil {
		return nil, fmt.Errorf("gateway decode: %w: %.200s", err, payload)
	}
	return &out, nil
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("content-type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

const bookSQL = `INSERT INTO appointments
 (id,lawyer_id,user_id,start_ms,status,idem_key,payload_hash)
VALUES (?,?,?,?, 'confirmed', ?,?)
ON CONFLICT (lawyer_id,start_ms)
WHERE status IN ('pending','confirmed')
DO NOTHING RETURNING id`

const activeSQL = `SELECT COUNT(*) AS n FROM appointments
WHERE lawyer_id=? AND start_ms=? AND status IN ('pending','confirmed')`

type appointment struct {
	ID          string `json:"id"`
	LawyerID    string `json:"lawyer_id"`
	UserID      string `json:"user_id"`
	StartMS     int64  `json:"start_ms"`
	IdemKey     string `json:"idem_key"`
	PayloadHash string `json:"payload_hash"`
}

func handleBook(w http.ResponseWriter, r *http.Request) {
	var a appointment
	if err := json.NewDecoder(r.Body).Decode(&a); err != nil {
		writeJSON(w, 400, map[string]any{"error": "bad_json"})
		return
	}
	res, err := query(bookSQL, a.ID, a.LawyerID, a.UserID, a.StartMS, a.IdemKey, a.PayloadHash)
	if err != nil {
		writeJSON(w, 502, map[string]any{"error": err.Error()})
		return
	}
	if len(res.Rows) > 0 {
		writeJSON(w, 201, map[string]any{"inserted": true, "id": res.Rows[0]["id"], "status": "created"})
		return
	}
	// No row: either the slot is taken or this idempotency key already exists.
	existing, err := query(`SELECT id,payload_hash,status FROM appointments WHERE user_id=? AND idem_key=?`, a.UserID, a.IdemKey)
	if err != nil {
		writeJSON(w, 502, map[string]any{"error": err.Error()})
		return
	}
	if len(existing.Rows) > 0 {
		row := existing.Rows[0]
		if row["payload_hash"] != a.PayloadHash {
			writeJSON(w, 409, map[string]any{"conflict": "IDEMPOTENT_CONFLICT", "id": row["id"]})
			return
		}
		writeJSON(w, 200, map[string]any{"inserted": false, "id": row["id"], "status": row["status"], "conflict": "IDEMPOTENT_REPLAY"})
		return
	}
	writeJSON(w, 409, map[string]any{"conflict": "SLOT_TAKEN"})
}

func handleCancel(w http.ResponseWriter, r *http.Request, id string) {
	user := r.URL.Query().Get("user_id")
	res, err := query(`UPDATE appointments SET status='cancelled'
WHERE id=? AND user_id=? AND status IN ('pending','confirmed')`, id, user)
	if err != nil {
		writeJSON(w, 502, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, 200, map[string]any{"changes": res.Changes})
}

func handleSlots(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	var start int64
	fmt.Sscan(q.Get("start_ms"), &start)
	res, err := query(activeSQL, q.Get("lawyer_id"), start)
	if err != nil {
		writeJSON(w, 502, map[string]any{"error": err.Error()})
		return
	}
	n := int64(0)
	if len(res.Rows) > 0 {
		switch v := res.Rows[0]["n"].(type) {
		case float64:
			n = int64(v)
		case json.Number:
			n, _ = v.Int64()
		}
	}
	writeJSON(w, 200, map[string]any{"active": n})
}

func handleEgress(w http.ResponseWriter, r *http.Request) {
	// Only the intercepted host must be reachable; anything else should fail
	// because the container starts with enableInternet: false.
	host := r.URL.Query().Get("host")
	if host == "" {
		host = "https://example.com"
	}
	client := &http.Client{Timeout: 8 * time.Second}
	resp, err := client.Get(host)
	if err != nil {
		writeJSON(w, 200, map[string]any{"reachable": false, "error": err.Error()})
		return
	}
	defer resp.Body.Close()
	writeJSON(w, 200, map[string]any{"reachable": true, "status": resp.StatusCode})
}

func main() {
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, map[string]any{"ok": true, "boot_id": bootID})
	})
	mux.HandleFunc("/slots", handleSlots)
	mux.HandleFunc("/appointments", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, 405, map[string]any{"error": "method"})
			return
		}
		handleBook(w, r)
	})
	mux.HandleFunc("/appointments/", func(w http.ResponseWriter, r *http.Request) {
		path := strings.TrimPrefix(r.URL.Path, "/appointments/")
		if strings.HasSuffix(path, "/cancel") && r.Method == http.MethodPost {
			handleCancel(w, r, strings.TrimSuffix(path, "/cancel"))
			return
		}
		writeJSON(w, 404, map[string]any{"error": "not_found"})
	})
	mux.HandleFunc("/egress", handleEgress)

	log.Printf("container listening on :8080 boot_id=%s d1=%s", bootID, d1URL)
	server := &http.Server{Addr: ":8080", Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	if err := server.ListenAndServe(); err != nil {
		log.Fatal(err)
	}
}
