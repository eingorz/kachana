# Changelog

## 0.4.0

- The logo and the mascot can be a picture whose colours are inverted in one of the themes, so that a black logo is white on the dark
  background. Which theme it is, is found out from the picture and can be changed by hand
- The settings show a logo or a mascot in both themes before it is saved

Known limits:

- This is an early version.
- The program runs only on Linux, on amd64 and arm64. The installer supports Debian and Ubuntu.
- The feed and the first post of a thread load the picture in its full resolution, so large photos can use a lot of mobile data.
- Pictures uploaded to 0.1.0 stay as they are, at most 2560 pixels; their originals were not kept.
- A picture can have 20 MB and 50 megapixels. Processing the largest ones takes a few seconds and up to about 450 MB of memory, one at a time.
- Animated WebP is accepted only for reactions and cannot be cropped.
- Videos in HEVC (H.265), which some phones record by default, are not accepted. Videos are not converted.
- Notifications need HTTPS, and on an iPhone also adding Kachana to the home screen first.

## 0.3.1

- Invites, password links and the link of the first setup have one address again, the public one. The setting `local-url` from 0.3.0 is
  gone; it does no harm in `kachana.conf` and the next `kachana config` or run of the installer removes it

Known limits:

- This is an early version.
- The program runs only on Linux, on amd64 and arm64. The installer supports Debian and Ubuntu.
- The feed and the first post of a thread load the picture in its full resolution, so large photos can use a lot of mobile data.
- Pictures uploaded to 0.1.0 stay as they are, at most 2560 pixels; their originals were not kept.
- A picture can have 20 MB and 50 megapixels. Processing the largest ones takes a few seconds and up to about 450 MB of memory, one at a time.
- Animated WebP is accepted only for reactions and cannot be cropped.
- Videos in HEVC (H.265), which some phones record by default, are not accepted. Videos are not converted.
- Notifications need HTTPS, and on an iPhone also adding Kachana to the home screen first.

## 0.3.0

- The admin can write any text in place of the name on the main page, without changing the name of the instance
- The preview on the main page shows greentext and lines, and the length of a video in one row; small pictures in lists have no length
- Invites, password links and the link of the first setup also come with an address for people in the same network as a server
  behind a router; the server finds it, or it is set with `local-url`
- The login page has a place for an invite, whole or just its code; an invite that does not work offers it too, and somebody who is
  logged in is told so. Links with a slash, a dot or a space at the end work
- Boards, categories and reactions are sorted by dragging, or with the keyboard, instead of typing numbers; the order is saved at
  once and can be undone. A new board needs only a name, and its settings open right in the list
- The arrow keys work on every page: up and down choose a row, left and right a tab or a board, Enter opens it
- The bar at the bottom shows only the keys that work at the moment

Known limits:

- This is an early version.
- The program runs only on Linux, on amd64 and arm64. The installer supports Debian and Ubuntu.
- The feed and the first post of a thread load the picture in its full resolution, so large photos can use a lot of mobile data.
- Pictures uploaded to 0.1.0 stay as they are, at most 2560 pixels; their originals were not kept.
- A picture can have 20 MB and 50 megapixels. Processing the largest ones takes a few seconds and up to about 450 MB of memory, one at a time.
- Animated WebP is accepted only for reactions and cannot be cropped.
- Videos in HEVC (H.265), which some phones record by default, are not accepted. Videos are not converted.
- The address for the local network is not offered with HTTPS, because nobody could log in there; [Running Kachana](docs/running.md)
  says what to do instead.
- The public and the local address are two sites for the browser, so people log in at each once.
- Notifications need HTTPS, and on an iPhone also adding Kachana to the home screen first.

## 0.2.0

- Administration in one place, with tabs and a single link in the menu; the addresses of its pages stay
- Overview: people, posts, threads, open reports, and for the admin also disk space, version and last backup
- Statistics with charts for moderators and the admin, counted from what the database already has
- Posts can be reported to the moderators; only the admin sees who reported
- Log of what moderators and the admin did, for the admin only
- A new thread needs an image or a video; replies do not, and threads from before stay as they are
- Pictures are shown whole everywhere; the one that starts a thread in its full size
- Pictures are stored in their full resolution; before, they were made smaller than 2560 pixels
- People are offered while an @mention is being written
- The button for adding a reaction is always under the text
- Avatars and reactions can be cropped before they are uploaded; an animated GIF stays animated
- Reactions can be animated WebP files
- All reactions can be downloaded as a [package](docs/emotes.md) and imported to another instance
- Thin lines divide all pages into a visible grid
- New logo, drawn by hand. It is also the default mascot on the main page and everywhere else; an uploaded or turned off mascot stays
- `kachana demo` is in English or Czech, by the language of the terminal

Known limits:

- This is an early version.
- The program runs only on Linux, on amd64 and arm64. The installer supports Debian and Ubuntu.
- The feed and the first post of a thread load the picture in its full resolution, so large photos can use a lot of mobile data.
- Pictures uploaded to 0.1.0 stay as they are, at most 2560 pixels; their originals were not kept.
- A picture can have 20 MB and 50 megapixels. Processing the largest ones takes a few seconds and up to about 450 MB of memory, one at a time.
- Animated WebP is accepted only for reactions and cannot be cropped.
- Videos in HEVC (H.265), which some phones record by default, are not accepted. Videos are not converted.
- Notifications need HTTPS, and on an iPhone also adding Kachana to the home screen first.

## 0.1.0

First release.

- Private instance for a group of friends, people join by an invite link
- Boards with a catalog and an archive, `>>quotes`, greentext, replies that appear live
- Each post under a name or anonymous; only the admin can see who wrote an anonymous post
- Feed with one thread per screen
- Photos in JPEG, PNG, WebP and GIF, videos in MP4 and WebM, without location and other metadata
- Reactions with your own images
- Can be added to the home screen of a phone, with notifications about replies and mentions
- Search and commands with `Ctrl K`, control from the keyboard
- Own name, logo, icon, mascot, colors and CSS for each instance
- Installer with automatic HTTPS, for a reverse proxy or the local network; backup, restore and update that goes back when
  it fails
- Import from BORD
- English and Czech

Known limits:

- This is an early version.
- The program runs only on Linux, on amd64 and arm64. The installer supports Debian and Ubuntu.
- Videos in HEVC (H.265), which some phones record by default, are not accepted. Videos are not converted.
- Notifications need HTTPS, and on an iPhone also adding Kachana to the home screen first.
