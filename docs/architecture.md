# Architecture

```
browser
   │  HTML from the server, a little JavaScript
   ▼
cmd/kachana ──── internal/config   options, variables, file
   │        └─── internal/ops      backup, restore and update
   ▼
internal/web                       pages, login, permissions
   ├── internal/markup             >>quotes, @mentions, :reactions: and greentext to safe HTML
   ├── internal/push               notifications and the installable app
   ├── internal/media              checks and re-encodes images
   ├── internal/video              checks videos and removes metadata, without conversion
   ├── internal/css                checks custom CSS
   ├── internal/auth               passwords, tokens, limits
   ├── internal/i18n               all texts, cs.json and en.json
   ▼
internal/store                     the only access to data
   ├── internal/feed               order of posts in the feed
   ├── internal/bordimport         reads dumps of BORD
   ▼
data directory: kachana.db (SQLite), uploads/, kachana.conf
```

- **Anonymity:** only `store` knows the author of an anonymous post. One place passes it on to templates, `viewPost` in
  `internal/web/posts.go`, and only for an admin. Search never looks at authors. Who reacted is not shown to anyone, because it
  would help to guess authors.
- **Feed:** first posts of threads, unseen ones first, then the others without an end. A post counts as seen after 0.8 seconds on the
  screen. The cursor is encrypted, because it contains a counter shared by everyone.
- **Live replies:** server-sent events in `internal/web/live.go`. Each connection renders the thread as the page would for that
  person and sends only the differences.
- **Images** are always re-encoded, so EXIF and GPS are gone. **Videos** in MP4 and WebM keep their picture and sound, only metadata is
  removed; the browser makes the preview while uploading.
- **Look of an instance:** the logo, icon, mascot and CSS are in the database, so they are in backups too. The default mascot is one
  file, `internal/web/static/mascot.svg`.
- **Migrations** are in `internal/store/migrations` and run at start.
- **Releases** are plain files: `VERSION`, `SHA256SUMS` and `kachana-linux-amd64` and `-arm64`. `internal/ops/doc.go` describes them.

## Tests

```sh
go test ./...
scripts/test-install.sh         # the installer, in disposable Docker containers
scripts/test-install-real.sh    # installation, backup, update and certificate with the real program
```

## Banner

`docs/logo.svg` is the only source of `docs/banner.png` and `docs/social-preview.png`. After changing it, run
`scripts/banner.sh` (needs `rsvg-convert` and ImageMagick).
