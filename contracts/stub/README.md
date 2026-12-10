# Reference stub catalog server

A tiny, dependency-free implementation of the [catalog protocol](../openapi.yaml)
with synthetic fixtures. It exists so plugin authors (and anyone reviewing the
client) can verify the four endpoints against a known-good server.

## Run

```bash
cd contracts/stub
go run .                       # 127.0.0.1:8099
go run . -addr 127.0.0.1:9000  # or PORT=9000 go run .
```

## Verify it

From the repository root:

```bash
python scripts/check_catalog_plugin.py http://127.0.0.1:8099
```

The checker validates the response shapes, the "arrays, never null" rule, the
stream header allow-list, paging, and unknown-id handling. Point the app at
`http://127.0.0.1:8099` in **Settings → Catalog** to browse the fixtures in the
real client: one synthetic movie and one synthetic series with two episodes.

## Fixtures

| id | kind | notes |
|---|---|---|
| `example-provider:example-feature` | movie | voiceovers `en` (default), `uk`; no seasons/episodes |
| `example-provider:example-show` | series | 1 season, 2 episodes (`...:1:1`, `...:1:2`) |

Streams point at `https://cdn.example/...` with `Referer`/`User-Agent` headers
only — exactly what a conforming server may send. Nothing here knows about any
real content source.
