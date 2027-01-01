# Running Kachana

`kachana help` lists all commands and options. Commands for a server installed by `install.sh` need `sudo`; they find the
data by themselves.

## Installer

```sh
curl -fsSL https://raw.githubusercontent.com/eingorz/kachana/main/install.sh -o install.sh
sudo sh install.sh           # asks
sh install.sh --help         # the same as options, for installing without questions
```

It downloads the program from the latest [release](https://github.com/eingorz/kachana/releases), checks its checksum, and creates the user and the service `kachana`.
Data is in `/var/lib/kachana`. Without systemd, for example in a container, it prints the command that starts the server.

| Mode | For |
|---|---|
| `https` | a domain that leads to this server, with ports 80 and 443 open; the certificate comes from Let's Encrypt |
| `proxy` | a port of your choice behind your own reverse proxy |
| `lan` | the local network over HTTP; without HTTPS, notifications and adding to the home screen do not work |

`sudo sh install.sh --uninstall` removes the program and keeps the data. Adding `--purge` deletes the data and backups too.

## Settings

Settings are in `kachana.conf` in the data directory:

```ini
addr = 0.0.0.0
port = 9000
url = https://ducks.example.com
trusted-proxy = 127.0.0.1
```

The same can be given as an option (`--port 9000`) or a variable (`KACHANA_PORT=9000`). An option wins over a variable, a
variable over the file. By default the server listens on `127.0.0.1:8080`, so only this computer can reach it.

The port and both addresses can also be changed by a command, after which the server has to be restarted:

```sh
sudo kachana config --port 9000 --url https://ducks.example.com
sudo systemctl restart kachana
```

- `url` is the address people open. Invite links and secure cookies depend on it, so set it when you use HTTPS.
- `local-url` is the address for people in the same network as the server, see below. `off` turns it off.
- `tls = auto` turns on HTTPS with its own certificate. The domain is taken from `url`, and ports 80 and 443 have to be
  reachable from the internet. `acme-url` selects another certificate authority.

### Server behind a router (NAT)

Forward a port on the router to the server and set `url` to the public address. Many routers do not let people inside the network open
that address. So Kachana finds the private address of the server and shows a second link next to every invite, password link and the
link of the first setup: one works *from anywhere*, the other *in the same network as the server*. Both open the same invite.
It is found only when the server listens on all addresses, and never in a container. Set it by hand when it is wrong:

```ini
url = http://198.51.100.7:9000
local-url = http://192.168.1.20:9000
```

Links are made only of these addresses, never of what a visitor's browser says. Everything else works the same at both, but each is a
separate site for the browser, so people log in at each once.

**With HTTPS** there is no second link: the login needs an encrypted connection, which `http://192.168.1.20` does not have. Make the public
name work inside instead, in one of these ways:

- add a DNS record in your router or local DNS server that leads the domain to the private address of the server (with a proxy, of the proxy),
- or turn on *NAT loopback*, also called *hairpin NAT*, in the router.

### Reverse proxy

Set `url` to the public address and `trusted-proxy` to the address of the proxy. Without `trusted-proxy`, Kachana ignores
`X-Forwarded-For` and the limit on login attempts is shared by everyone. The proxy has to let large uploads through: videos
can have 100 MB, unless the admin sets another limit.

## Backup and restore

```sh
sudo kachana backup                   # into backups in the data directory, the server may run
sudo kachana verify BACKUP.tar.gz
sudo kachana restore BACKUP.tar.gz    # the current data is kept aside
```

The admin sees the last backup in *Administration*, but only one in the `backups` directory; a copy elsewhere is not known there.

A backup has everything: the database, files, certificates and settings. Copy it to another machine.

## Update

```sh
sudo kachana update --check    # is there a new version?
sudo kachana update
```

The update makes a backup first. If the new version does not start, the old one comes back with its data. Without systemd,
stop the server before `update` and `restore`.

## Docker

```sh
docker run -d --name kachana --restart unless-stopped --read-only \
  -e KACHANA_URL=https://ducks.example.com \
  -p 127.0.0.1:8080:8080 -v kachana-data:/data kachana
docker exec kachana /kachana backup    # into /data/backups
```

Put the address of your reverse proxy, as the container sees it, into `KACHANA_TRUSTED_PROXY`. For its own certificate
instead of a proxy, replace the `-p` option by `-e KACHANA_TLS=auto -p 80:80 -p 443:443`.

To update, make a backup, build a new image and start it with the same volume. `compose.yaml` is something else: a local test with
sample data on port 8420.

## When custom CSS breaks the site

The page with the settings of the instance never loads custom CSS, so the admin can repair it at `/admin/instance`. It can also be turned off
on the server:

```sh
sudo -u kachana kachana css off
```

## Import from BORD

Start the server and create the admin account first. Then:

```sh
kachana import dump.sql --uploads uploads --dry-run    # only prints what would happen
kachana import dump.sql --uploads uploads
```

On a server from `install.sh`, put `sudo -u kachana` in front; that user has to be able to read the files. The dump is only read,
never run, and it is imported whole or not at all. Running the import again duplicates nothing and adds images that were
missing.

When a name from the dump is already taken, the import stops. `--rename old=new` gives the person another name,
`--link old=account` adds the old posts to an account that exists. Threads without a picture are imported too, although a new one needs a
picture or a video. Passwords are not transferred: send everyone a link for a new one from *Administration*, *People*. Stop the server for a
large import.
