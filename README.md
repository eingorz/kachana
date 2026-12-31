# Kachana

Soukromý imageboard pro partu kamarádů. Jedna instance je jedna parta a dovnitř se jde jen na pozvánku.
Boardy, thready, `>>odkazy`, greentext, katalog, archiv a posty pod jménem i anonymně.

Je to jedna binárka v Go. Nepotřebuje databázový server, PHP ani Node.

## Spuštění

Potřebuješ Go 1.27.

```sh
go build ./cmd/kachana
./kachana
```

Server vytvoří složku `kachana-data` a vypíše odkaz, kterým si založíš účet admina. Pak v menu vytvoř boardy
a v části Pozvánky odkaz pro ostatní.

Instance plná vymyšlených lidí a postů, v samostatné složce:

```sh
./kachana demo --data ukazka
```

Účty vypíše do terminálu, heslo mají všechny `kachna123`. Nedávej ji na internet.

## Port a adresa

Výchozí je `127.0.0.1:8080`, tedy jen tenhle počítač. Jiný port:

```sh
./kachana --port 9000            # přepínač
KACHANA_PORT=9000 ./kachana      # proměnná prostředí
```

Natrvalo to patří do souboru `kachana.conf` v datové složce:

```ini
port = 9000
addr = 0.0.0.0
url = https://kachny.example.com
trusted-proxy = 127.0.0.1
```

Přepínač má přednost před proměnnou a proměnná před souborem. Všechny volby vypíše `./kachana help`.

- `url` je adresa, kterou lidi otevírají. Řídí se jí odkazy na pozvánky a zabezpečení cookie, takže za HTTPS proxy ji nastav.
- `trusted-proxy` je adresa reverse proxy. Bez ní Kachana hlavičkám `X-Forwarded-For` nevěří a limit pokusů
  o přihlášení je společný pro všechny.

## Lokální test v Dockeru

```sh
docker compose up -d --build     # ukázková data na http://localhost:8420
docker compose stop              # zastavit
docker compose down -v           # smazat i s daty
```

## Architektura

```
prohlížeč
    │  HTML ze serveru, trocha JS
    ▼
cmd/kachana ──── internal/config   přepínače, proměnné, soubor
    │
    ▼
internal/web                       stránky, přihlášení, oprávnění
    ├── internal/markup            >>odkazy a greentext na bezpečné HTML
    ├── internal/media             kontrola a překódování obrázků
    ├── internal/auth              hesla, tokeny, limit pokusů
    ├── internal/i18n              všechny texty, cs.json a en.json
    ▼
internal/store                     jediný přístup k datům
    │
    ▼
datová složka: kachana.db (SQLite), uploads/, kachana.conf
```

- Autora anonymního postu zná jen `store`. Do šablony ho pustí jediné místo, `viewPost` v `internal/web/posts.go`,
  a to jen adminovi.
- Nahraný obrázek se vždy překóduje, takže v něm nezůstane EXIF ani GPS. Soubory se vydávají jen přihlášeným.
- Migrace databáze jsou v `internal/store/migrations` a běží při startu.
- Maskot je jeden soubor, `internal/web/static/mascot.svg`. Stačí obrys na průhledném pozadí (SVG nebo PNG),
  obarví se podle motivu.

Co je v plánu, popisuje [SPEC.md](SPEC.md). Font [Geist](https://github.com/vercel/geist-font) je pod licencí SIL OFL,
její text je v `internal/web/static/Geist-OFL.txt`.
