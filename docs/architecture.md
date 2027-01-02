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
   ├── internal/emotes             packages of reactions, a zip with emotes.json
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
- **Reports:** who reported a post is passed on in one place too, `viewReport` in `internal/web/moderation.go`, and only for an admin.
  Reporting one's own post behaves like any other report.
- **Statistics:** `internal/store/stats.go` returns numbers connected with people only when asked for an admin, so a moderator's page never has them.
  Charts are SVG made on the server in `internal/web/chart.go`; each comes with a hidden table for screen readers.
- **Log of moderation:** `store` writes it in the same transaction as the change, when the context says who is behind it (`store.By`,
  set for every request in `internal/web/server.go`). A new kind of change needs a call of `record` and a text `log.*`.
- **Order** of boards and reactions: `static/sort.js` sends the whole new order together with the one it began with, and
  `internal/store/order.go` refuses it when somebody changed the list meanwhile or something is missing. Other forms in the list are
  ordinary ones; the script takes the new list from the page that comes back.
- **Feed:** first posts of threads, unseen ones first, then the others without an end. A post counts as seen after 0.8 seconds on the
  screen. The cursor is encrypted, because it contains a counter shared by everyone.
- **Live replies:** server-sent events in `internal/web/live.go`. Each connection renders the thread as the page would for that
  person and sends only the differences.
- **Images** are always re-encoded in their full resolution, so EXIF and GPS are gone. Only one is processed at a time and it is turned in
  place, so the server needs at most about 450 MB of memory, whoever uploads. **Videos** in MP4 and WebM keep their picture and sound, only metadata is
  removed; the browser makes the preview while uploading.
  Crops of avatars and reactions are chosen in `static/crop.js`; the browser sends the original and five numbers, `internal/media/crop.go`
  checks them and does the cropping. Animated WebP has no encoder in Go, so its frames are decoded as a check and copied.
- **Inverted logo and mascot:** `internal/media/brand.go` guesses the theme, the database keeps it and a CSS filter does the rest, so there is only
  one file. `static/app.js` makes the same guess for the preview.
- **Look of an instance:** the logo, icon, mascot and CSS are in the database, so they are in backups too. The default mascot is the
  logo of Kachana.
- **Migrations** are in `internal/store/migrations` and run at start.
- **Releases** are plain files: `VERSION`, `SHA256SUMS` and `kachana-linux-amd64` and `-arm64`. `internal/ops/doc.go` describes them and
  `scripts/release.sh VERSION DIRECTORY` builds them from the last commit.

## Tests

```sh
go test ./...
scripts/test-install.sh         # the installer, in disposable Docker containers
scripts/test-install-real.sh    # installation, backup, update and certificate with the real program;
                                # RELEASE=DIRECTORY installs the files of a release
```

## Logo

The logo is one file, `internal/web/static/mark.svg`. To change it, replace the file and run `scripts/logo.sh` (needs
`rsvg-convert`). It draws the icon of the browser tab, all icons of the app and `docs/logo.svg`. The pictures in `docs/screens`
and `docs/social-preview.jpg` show the logo too, but they are made by hand. The drawing needs a `viewBox`, no `width` and `height`, and `currentColor` as its color; the script makes its lines bolder
where it is small.

The top bar shows the logo only in an instance that has the default name and no logo or icon of its own. The same drawing is the default
mascot, large on the main page, until the admin uploads another one or turns it off.

## Licences of dependencies

`kachana licenses` prints the licences of Kachana and of everything inside the program, so a release does not need any more files.
After a change of dependencies, run `scripts/licenses.sh`; a test fails when a module is missing.
