// Reference stub catalog server for the Kadrbox catalog protocol v1
// (contracts/openapi.yaml). It exists so a plugin author — and a client
// reviewer — can prove the four endpoints against a known-good server
// without any real content source. Every host and title is synthetic.
//
// Run:  go run .            (listens on 127.0.0.1:8099, or $PORT)
//       go run . -addr :9000
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"
)

const (
	providerID = "example-provider"
	catalogID  = "example-media"
)

type item struct {
	ID            string   `json:"id"`
	Segment       string   `json:"segment"`
	Provider      string   `json:"provider"`
	Kind          string   `json:"kind"`
	Title         string   `json:"title"`
	OriginalTitle string   `json:"original_title"`
	Year          *int     `json:"year"`
	Rating        *float64 `json:"rating"`
	Genres        []string `json:"genres"`
	Description   *string  `json:"description"`
	PosterURL     *string  `json:"poster_url"`
	BackdropURL   *string  `json:"backdrop_url"`
	DurationMs    *int64   `json:"duration_ms"`
	ExternalID    string   `json:"external_id"`
}

func strp(s string) *string { return &s }
func intp(i int) *int       { return &i }
func f64p(f float64) *float64 {
	return &f
}
func i64p(i int64) *int64 { return &i }

var fixtures = []item{
	{
		ID: "example-provider:example-feature", Segment: providerID, Provider: providerID,
		Kind: "movie", Title: "Example Feature", OriginalTitle: "Example Feature",
		Year: intp(2021), Rating: f64p(7.8), Genres: []string{"science fiction", "adventure"},
		Description: strp("Synthetic example record. Not a real title."),
		PosterURL:   strp("https://cdn.example/posters/example-feature.jpg"),
		BackdropURL: strp("https://cdn.example/backdrops/example-feature.jpg"),
		DurationMs:  i64p(9300000), ExternalID: "example-feature",
	},
	{
		ID: "example-provider:example-show", Segment: providerID, Provider: providerID,
		Kind: "series", Title: "Example Show", OriginalTitle: "Example Show",
		Year: intp(2024), Rating: f64p(8.1), Genres: []string{"drama"},
		Description: strp("Synthetic example series. Not a real title."),
		PosterURL:   strp("https://cdn.example/posters/example-show.jpg"),
		BackdropURL: strp("https://cdn.example/backdrops/example-show.jpg"),
		DurationMs:  nil, ExternalID: "example-show",
	},
}

var voiceovers = []map[string]any{
	{"id": "en", "label": "English", "lang": "en", "default": true},
	{"id": "uk", "label": "Ukrainian", "lang": "uk", "default": false},
}

type episode struct {
	ID         string   `json:"id"`
	Season     int      `json:"season"`
	Number     int      `json:"number"`
	Title      string   `json:"title"`
	DurationMs *int64   `json:"duration_ms"`
	Released   string   `json:"released"`
	Voiceovers []string `json:"voiceovers"`
}

var showEpisodes = []episode{
	{ID: "example-provider:example-show:1:1", Season: 1, Number: 1, Title: "Example Episode One", DurationMs: i64p(3120000), Released: "2024-03-01", Voiceovers: []string{"en", "uk"}},
	{ID: "example-provider:example-show:1:2", Season: 1, Number: 2, Title: "Example Episode Two", DurationMs: i64p(2980000), Released: "2024-03-08", Voiceovers: []string{"en", "uk"}},
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func findItem(id string) *item {
	for i := range fixtures {
		if fixtures[i].ID == id {
			return &fixtures[i]
		}
	}
	return nil
}

func handleStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"protocol_version": 1,
		"app":              "Example Provider",
		"catalog_id":       catalogID,
		"capabilities":     []string{"search", "details", "streams", "subtitles", "voiceovers", "paging"},
	})
}

func handleSearch(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	kind := r.URL.Query().Get("kind")
	page := r.URL.Query().Get("page")
	limit := 25
	if v := r.URL.Query().Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 100 {
			writeErr(w, http.StatusBadRequest, "invalid limit")
			return
		}
		limit = n
	}
	offset := 0
	if page != "" {
		n, err := strconv.Atoi(page)
		if err != nil || n < 0 {
			writeErr(w, http.StatusBadRequest, "invalid page")
			return
		}
		offset = n
	}

	matched := []item{}
	for _, it := range fixtures {
		if kind != "" && it.Kind != kind {
			continue
		}
		if q != "" &&
			!strings.Contains(strings.ToLower(it.Title), strings.ToLower(q)) &&
			!strings.Contains(strings.ToLower(it.OriginalTitle), strings.ToLower(q)) {
			continue
		}
		matched = append(matched, it)
	}

	var nextPage any = nil
	hasMore := false
	pageItems := []item{}
	if offset < len(matched) {
		end := offset + limit
		if end > len(matched) {
			end = len(matched)
		}
		pageItems = matched[offset:end]
		if end < len(matched) {
			hasMore = true
			nextPage = strconv.Itoa(end)
		}
	}
	if pageItems == nil {
		pageItems = []item{}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"query":     strings.ToLower(q),
		"canonical": strings.ReplaceAll(strings.ToLower(q), " ", "-"),
		"took_ms":   time.Since(start).Milliseconds(),
		"segments": []map[string]any{{
			"id":         providerID,
			"label":      "Example Provider",
			"provider":   providerID,
			"status":     "ok",
			"item_count": len(pageItems),
		}},
		"items":        pageItems,
		"filtered_out": 0,
		"next_page":    nextPage,
		"has_more":     hasMore,
	})
}

func handleDetails(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("id")
	if id == "" {
		writeErr(w, http.StatusBadRequest, "id is required")
		return
	}
	it := findItem(id)
	if it == nil {
		writeErr(w, http.StatusNotFound, "no such item")
		return
	}
	resp := map[string]any{
		"item":       *it,
		"voiceovers": voiceovers,
		"seasons":    []any{},
		"episodes":   []any{},
	}
	if it.Kind == "series" {
		resp["seasons"] = []map[string]any{
			{"number": 1, "label": "Season 1", "episode_count": len(showEpisodes)},
		}
		resp["episodes"] = showEpisodes
	}
	writeJSON(w, http.StatusOK, resp)
}

func handleStreams(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	id := q.Get("id")
	if id == "" {
		writeErr(w, http.StatusBadRequest, "id is required")
		return
	}
	voiceover := q.Get("voiceover")
	if voiceover == "" {
		voiceover = "en"
	}

	slug := ""
	switch {
	case id == "example-provider:example-feature":
		slug = "example-feature"
	case id == "example-provider:example-show":
		season, ep := q.Get("season"), q.Get("episode")
		if season == "" || ep == "" {
			writeErr(w, http.StatusBadRequest, "season and episode are required for a series")
			return
		}
		slug = fmt.Sprintf("example-show-s%se%s", season, ep)
	default:
		// Episode ids from /details: example-provider:example-show:1:1
		parts := strings.Split(id, ":")
		if len(parts) == 4 && parts[0] == providerID && parts[1] == "example-show" {
			slug = fmt.Sprintf("example-show-s%se%s", parts[2], parts[3])
		} else {
			writeErr(w, http.StatusNotFound, "no streams for this id")
			return
		}
	}

	headers := map[string]string{
		"Referer":    "https://catalog.example/",
		"User-Agent": "Kadrbox/1.0",
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"streams": []map[string]any{{
			"url":       fmt.Sprintf("https://cdn.example/hls/%s/master.m3u8", slug),
			"quality":   "1080p",
			"voiceover": voiceover,
			"headers":   headers,
		}},
		"subtitles": []map[string]any{{
			"url":     fmt.Sprintf("https://cdn.example/subs/%s.en.vtt", slug),
			"label":   "English",
			"lang":    "en",
			"format":  "vtt",
			"headers": map[string]string{"Referer": "https://catalog.example/"},
		}},
	})
}

func main() {
	addr := flag.String("addr", "", "listen address (default 127.0.0.1:$PORT or 127.0.0.1:8099)")
	flag.Parse()
	if *addr == "" {
		port := os.Getenv("PORT")
		if port == "" {
			port = "8099"
		}
		*addr = "127.0.0.1:" + port
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/status", handleStatus)
	mux.HandleFunc("/search", handleSearch)
	mux.HandleFunc("/details", handleDetails)
	mux.HandleFunc("/streams", handleStreams)
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		writeErr(w, http.StatusNotFound, "not a catalog endpoint")
	})

	log.Printf("catalog stub listening on %s", *addr)
	log.Fatal(http.ListenAndServe(*addr, mux))
}
