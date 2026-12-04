package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
)

func setup(t *testing.T) *httptest.Server {
	s, err := New(fmt.Sprintf("file:%s?mode=memory&cache=shared", t.Name()))
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(s.Handler())
	t.Cleanup(ts.Close)
	return ts
}

func do(t *testing.T, method, url, body string) (int, map[string]any) {
	req, _ := http.NewRequest(method, url, bytes.NewBufferString(body))
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out map[string]any
	json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

func TestIntakeValidatesDedupesAndReportsPerRowReasons(t *testing.T) {
	ts := setup(t)
	body := `{"cards":[
	  {"sku":"A1","name":"Charizard","set":"Base","condition":"NM","price_cents":50000},
	  {"sku":"A1","name":"Charizard","set":"Base","condition":"NM","price_cents":50000},
	  {"sku":"B2","name":"Pikachu","set":"Base","condition":"MINT","price_cents":900},
	  {"sku":"C3","name":"Mew","set":"Promo","condition":"LP","price_cents":0},
	  {"sku":"","name":"x","set":"y","condition":"NM","price_cents":1}]}`
	code, out := do(t, "POST", ts.URL+"/vendors/v1/intake", body)
	if code != 200 || out["accepted"].(float64) != 1 || len(out["rejected"].([]any)) != 4 {
		t.Fatalf("%d %v", code, out)
	}
	// resubmitting the same SKU from the same vendor is rejected, from a different vendor is fine
	_, again := do(t, "POST", ts.URL+"/vendors/v1/intake", `{"cards":[{"sku":"A1","name":"Charizard","set":"Base","condition":"NM","price_cents":1}]}`)
	if again["accepted"].(float64) != 0 {
		t.Fatalf("duplicate accepted: %v", again)
	}
	_, other := do(t, "POST", ts.URL+"/vendors/v2/intake", `{"cards":[{"sku":"A1","name":"Charizard","set":"Base","condition":"NM","price_cents":1}]}`)
	if other["accepted"].(float64) != 1 {
		t.Fatalf("%v", other)
	}
	if code, _ := do(t, "POST", ts.URL+"/vendors/v1/intake", `{"cards":[]}`); code != 400 {
		t.Fatal("empty batch must be 400")
	}
}

func TestStateMachineOrderIsEnforced(t *testing.T) {
	ts := setup(t)
	do(t, "POST", ts.URL+"/vendors/v1/intake", `{"cards":[{"sku":"A1","name":"C","set":"S","condition":"NM","price_cents":100}]}`)
	if code, _ := do(t, "POST", ts.URL+"/cards/1/ship", `{"order_id":"o1"}`); code != 409 {
		t.Fatalf("shipping before audit: %d", code)
	}
	if code, _ := do(t, "POST", ts.URL+"/cards/1/audit", ``); code != 200 {
		t.Fatal("audit")
	}
	if code, _ := do(t, "POST", ts.URL+"/cards/1/audit", ``); code != 409 {
		t.Fatal("double audit should conflict")
	}
	if code, _ := do(t, "POST", ts.URL+"/cards/1/ship", `{}`); code != 400 {
		t.Fatal("ship needs order_id")
	}
	if code, _ := do(t, "POST", ts.URL+"/cards/1/ship", `{"order_id":"o1"}`); code != 200 {
		t.Fatal("ship")
	}
	if code, _ := do(t, "POST", ts.URL+"/cards/99/audit", ``); code != 404 {
		t.Fatal("missing card")
	}
	_, sum := do(t, "GET", ts.URL+"/inventory/summary", "")
	if sum["SHIPPED"].(map[string]any)["value_cents"].(float64) != 100 {
		t.Fatalf("%v", sum)
	}
}

func TestConcurrentShipsExactlyOneWins(t *testing.T) {
	ts := setup(t)
	do(t, "POST", ts.URL+"/vendors/v1/intake", `{"cards":[{"sku":"A1","name":"C","set":"S","condition":"NM","price_cents":100}]}`)
	do(t, "POST", ts.URL+"/cards/1/audit", ``)
	var wins, conflicts int32
	var wg sync.WaitGroup
	for i := 0; i < 25; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			code, _ := do(t, "POST", ts.URL+"/cards/1/ship", fmt.Sprintf(`{"order_id":"o%d"}`, i))
			if code == 200 {
				atomic.AddInt32(&wins, 1)
			} else if code == 409 {
				atomic.AddInt32(&conflicts, 1)
			}
		}(i)
	}
	wg.Wait()
	if wins != 1 || conflicts != 24 {
		t.Fatalf("wins=%d conflicts=%d", wins, conflicts)
	}
}

func cardPNG(seed int64, size int, bright int) []byte {
	r := rand.New(rand.NewSource(seed))
	var cells [12][12]int
	for y := range cells {
		for x := range cells[y] {
			cells[y][x] = r.Intn(200)
		}
	}
	img := image.NewGray(image.Rect(0, 0, size, size))
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			img.SetGray(x, y, color.Gray{uint8(cells[y*12/size][x*12/size] + bright)})
		}
	}
	var buf bytes.Buffer
	png.Encode(&buf, img)
	return buf.Bytes()
}

func TestCatalogAndIdentifyOverHTTP(t *testing.T) {
	ts := setup(t)
	for i := int64(1); i <= 5; i++ {
		resp, _ := http.Post(fmt.Sprintf("%s/catalog?id=c%d&name=Card%%20%d", ts.URL, i, i), "image/png", bytes.NewReader(cardPNG(i, 240, 0)))
		if resp.StatusCode != 200 {
			t.Fatal(resp.StatusCode)
		}
	}
	resp, _ := http.Post(ts.URL+"/identify", "image/png", bytes.NewReader(cardPNG(3, 150, 20)))
	var out map[string]map[string]any
	json.NewDecoder(resp.Body).Decode(&out)
	if out["match"]["id"] != "c3" || out["match"]["name"] != "Card 3" {
		t.Fatalf("%v", out)
	}
	resp, _ = http.Post(ts.URL+"/identify", "image/png", bytes.NewReader(cardPNG(777, 240, 0)))
	var none map[string]any
	json.NewDecoder(resp.Body).Decode(&none)
	if none["match"] != nil {
		t.Fatalf("unknown card matched: %v", none)
	}
	if resp, _ = http.Post(ts.URL+"/identify", "image/png", bytes.NewReader([]byte("not an image"))); resp.StatusCode != 400 {
		t.Fatal("garbage body must be 400")
	}
}

func TestCatalogSurvivesRestart(t *testing.T) {
	dsn := fmt.Sprintf("file:%s?mode=memory&cache=shared", t.Name())
	s1, _ := New(dsn)
	ts := httptest.NewServer(s1.Handler())
	http.Post(ts.URL+"/catalog?id=c1&name=One", "image/png", bytes.NewReader(cardPNG(1, 240, 0)))
	ts.Close()
	s2, err := New(dsn) // same db, fresh process state
	if err != nil {
		t.Fatal(err)
	}
	ts2 := httptest.NewServer(s2.Handler())
	defer ts2.Close()
	resp, _ := http.Post(ts2.URL+"/identify", "image/png", bytes.NewReader(cardPNG(1, 240, 0)))
	var out map[string]map[string]any
	json.NewDecoder(resp.Body).Decode(&out)
	if out["match"]["id"] != "c1" {
		t.Fatalf("%v", out)
	}
}
