<h1><picture>
<source media="(max-width: 600px)" srcset="docs/screens/hero-mobile.webp">
<img src="docs/screens/hero.webp" alt="Kachana: the name in the middle of a wall of threads with their pictures" width="100%">
</picture></h1>

[![CI](https://github.com/eingorz/kachana/actions/workflows/ci.yml/badge.svg)](https://github.com/eingorz/kachana/actions/workflows/ci.yml)

Kachana is easy private social media for your friends: an imageboard that runs on your own server and lets people in
only by invite.

> [!NOTE]
> This is an early version, 0.4.0.

## Features

- **Boards and threads:** every thread starts with a picture or a video; catalog, archive, `>>quotes`, greentext and replies that
  appear live
- **Name or anonymous:** chosen for every post; anonymous authors get a number within the thread
- **Mentions:** people are offered after you type `@`
- **Feed:** one thread per screen, swipe for the next one, new ones first
- **Photos and videos:** full resolution, location and other metadata are removed, files are visible only after login
- **Reactions:** your own images, also animated and usable in posts as `:name:`; [move them](docs/emotes.md) between instances in a zip
- **Administration:** reported posts, people, invites, statistics, boards sorted by dragging, and a log of what moderators did
- **On the phone:** can be added to the home screen and notifies about replies and mentions
- **Keyboard:** `Ctrl K` searches threads and posts and runs commands, the arrows and `Enter` work on every page, `?` lists the other keys
- **Languages:** English and Czech

The admin of an instance can see who wrote an anonymous post. Moderators and everyone else cannot, and the rules page of
every instance says so.

<p>
<picture>
<source media="(max-width: 600px)" srcset="docs/screens/phones-mobile.webp">
<img src="docs/screens/phones.webp" alt="Three phones: the feed, a thread and the list of boards" width="100%">
</picture>
</p>

<p>
<picture>
<source media="(max-width: 600px)" srcset="docs/screens/thread-mobile.webp">
<img src="docs/screens/thread.webp" alt="A whole thread about a cat that sits on the server" width="100%">
</picture>
</p>

<p>
<picture>
<source media="(max-width: 600px)" srcset="docs/screens/search-mobile.webp">
<img src="docs/screens/search.webp" alt="Ctrl K: threads and posts for the word schnitzel" width="100%">
</picture>
</p>

## Install

**Debian or Ubuntu**, on amd64 or arm64:

```sh
curl -fsSL https://raw.githubusercontent.com/eingorz/kachana/main/install.sh | sudo sh
```

It asks how people will connect: over HTTPS with a certificate it gets by itself, behind your reverse proxy, or only in
the local network. Then it starts a service and prints a link. Open it to create the admin account, choose the look and
boards, and get the first invite.

**Docker:**

```sh
git clone https://github.com/eingorz/kachana
cd kachana
docker build -t kachana .
docker run -d --name kachana --restart unless-stopped \
  -p 127.0.0.1:8080:8080 -v kachana-data:/data kachana
docker logs kachana    # the link to the setup
```

**From source**, with Go 1.27:

```sh
git clone https://github.com/eingorz/kachana
cd kachana
go build ./cmd/kachana
./kachana
```

To look around first, `./kachana demo --data demo` starts an instance full of made-up people and posts. Keep
it on your computer: all its accounts share one password.

HTTPS, ports, backups and updates are described in [Running Kachana](docs/running.md).

## Make it yours

Kachana is only the default name. In *Administration*, the admin changes the name, logo (a picture, also one that inverts with the theme, or a text), app icon,
mascot, accent color, theme and the name of anonymous people, and can add custom CSS. The new name and icon are used
everywhere, including notifications and the home screen of a phone. Everyone can pick an accent and a theme of their
own.

## Coming from BORD

`kachana import dump.sql --uploads uploads` brings over users, boards and posts from a [BORD](docs/running.md#import-from-bord)
database dump; passwords are not transferred.

## Architecture

```mermaid
flowchart TD
    browser["Browser or phone"] -- "pages, live replies" --> web["Web server"]
    web -- "Web Push" --> browser
    web --> media["Photos and videos: check, remove metadata"]
    web --> store["Store: the only access to data"]
    media --> store
    store --> data[("Data directory: SQLite, uploads, settings")]
    cli["Commands: backup, restore, update, import"] --> data
```

It is one program in Go with everything inside: no database server, no Node. Pages are rendered on the server, with a little
JavaScript for the feed, live replies and keys. All data is in one directory. More in
[docs/architecture.md](docs/architecture.md), plans are in the [spec](SPEC.md) (in Czech).

## Licence

[MIT](LICENSE). The licences of dependencies are printed by `kachana licenses`.
The fonts [Geist Mono](internal/web/static/Geist-OFL.txt) and [Syne](internal/web/static/Syne-OFL.txt) are under the OFL 1.1.
The photos in the screenshots are public domain or CC0, [by these people](docs/screens/photos.md).
