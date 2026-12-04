// Package server: vendor intake, warehouse audit/ship state machine, inventory summary, and card identification.
package server

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"net/http"
	"strings"
	"sync"

	"github.com/iwang-1/card-ops/phash"
	_ "modernc.org/sqlite"
)

const schema = `
CREATE TABLE IF NOT EXISTS cards (
  id INTEGER PRIMARY KEY AUTOINCREMENT, vendor TEXT NOT NULL, sku TEXT NOT NULL, name TEXT NOT NULL, card_set TEXT NOT NULL,
  condition TEXT NOT NULL, price_cents INTEGER NOT NULL CHECK (price_cents > 0),
  status TEXT NOT NULL DEFAULT 'RECEIVED' CHECK (status IN ('RECEIVED','AUDITED','SHIPPED')),
  order_id TEXT, UNIQUE (vendor, sku));
CREATE TABLE IF NOT EXISTS catalog (id TEXT PRIMARY KEY, name TEXT NOT NULL, hash INTEGER NOT NULL);`

var conditions = map[string]bool{"NM": true, "LP": true, "MP": true, "HP": true, "DMG": true}

type Server struct {
	db      *sql.DB
	mu      sync.RWMutex
	catalog []phash.Ref
	names   map[string]string
}

func New(dsn string) (*Server, error) {
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1) // sqlite: one writer; serialises transitions
	if _, err := db.Exec(schema); err != nil {
		return nil, err
	}
	s := &Server{db: db, names: map[string]string{}}
	rows, err := db.Query(`SELECT id, name, hash FROM catalog`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id, name string
		var h int64
		if err := rows.Scan(&id, &name, &h); err != nil {
			return nil, err
		}
		s.catalog = append(s.catalog, phash.Ref{ID: id, Hash: uint64(h)})
		s.names[id] = name
	}
	return s, rows.Err()
}

type IntakeCard struct {
	SKU        string `json:"sku"`
	Name       string `json:"name"`
	Set        string `json:"set"`
	Condition  string `json:"condition"`
	PriceCents int    `json:"price_cents"`
}

type Rejection struct {
	Index  int    `json:"index"`
	SKU    string `json:"sku"`
	Reason string `json:"reason"`
}

func validate(c IntakeCard) string {
	switch {
	case strings.TrimSpace(c.SKU) == "" || strings.TrimSpace(c.Name) == "" || strings.TrimSpace(c.Set) == "":
		return "sku, name and set are required"
	case !conditions[c.Condition]:
		return "condition must be one of NM, LP, MP, HP, DMG"
	case c.PriceCents <= 0:
		return "price_cents must be positive"
	}
	return ""
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /vendors/{vendor}/intake", s.intake)
	mux.HandleFunc("POST /cards/{id}/audit", s.transition("RECEIVED", "AUDITED"))
	mux.HandleFunc("POST /cards/{id}/ship", s.transition("AUDITED", "SHIPPED"))
	mux.HandleFunc("GET /cards", s.list)
	mux.HandleFunc("GET /inventory/summary", s.summary)
	mux.HandleFunc("POST /catalog", s.addCatalog)
	mux.HandleFunc("POST /identify", s.identify)
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "ok") })
	return cors(mux)
}

func cors(h http.Handler) http.Handler { // dev-only: Vite runs on another origin
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type")
		if r.Method == http.MethodOptions {
			return
		}
		h.ServeHTTP(w, r)
	})
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

func (s *Server) intake(w http.ResponseWriter, r *http.Request) {
	vendor := r.PathValue("vendor")
	var body struct{ Cards []IntakeCard `json:"cards"` }
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&body); err != nil || len(body.Cards) == 0 || len(body.Cards) > 500 {
		writeJSON(w, 400, map[string]string{"error": "body must be {cards:[1..500 items]}"})
		return
	}
	tx, err := s.db.Begin()
	if err != nil {
		writeJSON(w, 500, map[string]string{"error": err.Error()})
		return
	}
	defer tx.Rollback()
	accepted, rejected, seen := 0, []Rejection{}, map[string]bool{}
	for i, c := range body.Cards {
		if reason := validate(c); reason != "" {
			rejected = append(rejected, Rejection{i, c.SKU, reason})
			continue
		}
		if seen[c.SKU] {
			rejected = append(rejected, Rejection{i, c.SKU, "duplicate sku within batch"})
			continue
		}
		seen[c.SKU] = true
		res, err := tx.Exec(`INSERT INTO cards(vendor, sku, name, card_set, condition, price_cents) VALUES (?,?,?,?,?,?) ON CONFLICT(vendor, sku) DO NOTHING`,
			vendor, c.SKU, c.Name, c.Set, c.Condition, c.PriceCents)
		if err != nil {
			writeJSON(w, 500, map[string]string{"error": err.Error()})
			return
		}
		if n, _ := res.RowsAffected(); n == 0 {
			rejected = append(rejected, Rejection{i, c.SKU, "sku already received from this vendor"})
			continue
		}
		accepted++
	}
	if err := tx.Commit(); err != nil {
		writeJSON(w, 500, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, 200, map[string]any{"accepted": accepted, "rejected": rejected})
}

// transition moves a card between statuses with a compare-and-set UPDATE, so concurrent requests can't both win.
func (s *Server) transition(from, to string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		var orderID any
		if to == "SHIPPED" {
			var b struct{ OrderID string `json:"order_id"` }
			if json.NewDecoder(r.Body).Decode(&b) != nil || b.OrderID == "" {
				writeJSON(w, 400, map[string]string{"error": "order_id required"})
				return
			}
			orderID = b.OrderID
		}
		res, err := s.db.Exec(`UPDATE cards SET status = ?, order_id = COALESCE(?, order_id) WHERE id = ? AND status = ?`, to, orderID, id, from)
		if err != nil {
			writeJSON(w, 500, map[string]string{"error": err.Error()})
			return
		}
		if n, _ := res.RowsAffected(); n == 0 {
			var cur string
			if s.db.QueryRow(`SELECT status FROM cards WHERE id = ?`, id).Scan(&cur) == sql.ErrNoRows {
				writeJSON(w, 404, map[string]string{"error": "no such card"})
			} else {
				writeJSON(w, 409, map[string]string{"error": fmt.Sprintf("card is %s; need %s", cur, from)})
			}
			return
		}
		writeJSON(w, 200, map[string]string{"id": id, "status": to})
	}
}

func (s *Server) list(w http.ResponseWriter, r *http.Request) {
	q, args := `SELECT id, vendor, sku, name, card_set, condition, price_cents, status FROM cards`, []any{}
	if st := r.URL.Query().Get("status"); st != "" {
		q += ` WHERE status = ?`
		args = append(args, st)
	}
	rows, err := s.db.Query(q+` ORDER BY id LIMIT 500`, args...)
	if err != nil {
		writeJSON(w, 500, map[string]string{"error": err.Error()})
		return
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var id, price int
		var vendor, sku, name, set, cond, status string
		rows.Scan(&id, &vendor, &sku, &name, &set, &cond, &price, &status)
		out = append(out, map[string]any{"id": id, "vendor": vendor, "sku": sku, "name": name, "set": set, "condition": cond, "price_cents": price, "status": status})
	}
	writeJSON(w, 200, out)
}

func (s *Server) summary(w http.ResponseWriter, r *http.Request) {
	rows, err := s.db.Query(`SELECT status, COUNT(*), COALESCE(SUM(price_cents),0) FROM cards GROUP BY status`)
	if err != nil {
		writeJSON(w, 500, map[string]string{"error": err.Error()})
		return
	}
	defer rows.Close()
	out := map[string]map[string]int{}
	for rows.Next() {
		var st string
		var n, v int
		rows.Scan(&st, &n, &v)
		out[st] = map[string]int{"count": n, "value_cents": v}
	}
	writeJSON(w, 200, out)
}

func decodeImage(r *http.Request) (image.Image, error) {
	data, err := io.ReadAll(http.MaxBytesReader(nil, r.Body, 8<<20))
	if err != nil {
		return nil, err
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	return img, err
}

func (s *Server) addCatalog(w http.ResponseWriter, r *http.Request) {
	id, name := r.URL.Query().Get("id"), r.URL.Query().Get("name")
	img, err := decodeImage(r)
	if id == "" || name == "" || err != nil {
		writeJSON(w, 400, map[string]string{"error": "need ?id=&name= and a PNG/JPEG body"})
		return
	}
	h := phash.DHash(img)
	if _, err := s.db.Exec(`INSERT INTO catalog(id, name, hash) VALUES (?,?,?) ON CONFLICT(id) DO UPDATE SET name=excluded.name, hash=excluded.hash`, id, name, int64(h)); err != nil {
		writeJSON(w, 500, map[string]string{"error": err.Error()})
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	replaced := false
	for i := range s.catalog {
		if s.catalog[i].ID == id {
			s.catalog[i].Hash, replaced = h, true
		}
	}
	if !replaced {
		s.catalog = append(s.catalog, phash.Ref{ID: id, Hash: h})
	}
	s.names[id] = name
	writeJSON(w, 200, map[string]any{"id": id, "hash": fmt.Sprintf("%016x", h)})
}

func (s *Server) identify(w http.ResponseWriter, r *http.Request) {
	img, err := decodeImage(r)
	if err != nil {
		writeJSON(w, 400, map[string]string{"error": "body must be a PNG/JPEG image"})
		return
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	m, ok := phash.Identify(s.catalog, phash.DHash(img), 12, 4)
	if !ok {
		writeJSON(w, 200, map[string]any{"match": nil})
		return
	}
	writeJSON(w, 200, map[string]any{"match": map[string]any{"id": m.ID, "name": s.names[m.ID], "distance": m.Distance, "margin": m.Margin}})
}
