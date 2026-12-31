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

## Instalace na server

Debian nebo Ubuntu, se systemd i v kontejneru bez něj:

```sh
sudo sh install.sh                 # zeptá se na režim, doménu a port
sudo sh install.sh --help          # totéž jde zadat volbami
```

Skript stáhne binárku z vydání, ověří kontrolní součet, založí uživatele a službu `kachana` a data dá do
`/var/lib/kachana`. Režimy jsou vlastní HTTPS, vlastní port za reverse proxy a jen lokální síť. Bez systemd vypíše
příkaz, kterým se server spustí na popředí. Žádné vydání zatím není zveřejněné, zdroj jde změnit přes `--release-url`.

### Vlastní HTTPS

```ini
url = https://kachny.example.com
tls = auto
addr = 0.0.0.0
```

Certifikát vystaví Let's Encrypt a leží v `certs` v datové složce. Doména musí vést na server a porty 80 a 443 musí být
dostupné zvenku. Na portu 80 je jen ověření domény, `/healthz` a přesměrování. O certifikát se žádá výhradně pro doménu
z `url`. Jinou autoritu s protokolem ACME nastaví `acme-url`.

### Záloha, obnova a aktualizace

```sh
sudo kachana backup                # archiv do složky backups v datech, server může běžet
sudo kachana verify ZÁLOHA.tar.gz
sudo kachana restore ZÁLOHA.tar.gz # současná data odloží stranou
sudo kachana update                # nejdřív zálohuje; když nová verze nenaběhne, vrátí starou i s daty
```

V záloze je databáze včetně klíče pro notifikace, všechny soubory včetně obrázků reakcí, certifikáty a `kachana.conf`.
Bez systemd server před `restore` a `update` zastav.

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

Port a veřejnou adresu změní i příkaz. Ověří, že je port volný, a zbytek souboru nechá být. Platí po restartu.

```sh
kachana config                     # ukáže současné nastavení
kachana config --port 9000 --url https://kachny.example.com
```

- `url` je adresa, kterou lidi otevírají. Řídí se jí odkazy na pozvánky a zabezpečení cookie, takže za HTTPS proxy ji nastav.
- `trusted-proxy` je adresa reverse proxy. Bez ní Kachana hlavičkám `X-Forwarded-For` nevěří a limit pokusů
  o přihlášení je společný pro všechny.

## Import z BORDu

Nejdřív spusť server a založ si účet admina. Pak:

```sh
./kachana import dump.sql --uploads uploads --dry-run   # jen vypíše, co by se stalo
./kachana import dump.sql --uploads uploads
```

Dump se nikdy nespouští, jen čte, a zapíše se buď celý, nebo vůbec. Opakované spuštění nic nezdvojí a doplní
obrázky, které minule chyběly. Když jméno z dumpu už na instanci je, import skončí a chce rozhodnutí:
`--rename staré=nové` založí účet pod jiným jménem, `--link staré=účet` připíše staré posty účtu, který tu už je.
Převedou se obrázky i videa MP4 a WebM, video ale nebude mít náhled.
Hesla se nepřenášejí, každému pošli odkaz na nové heslo z části Lidé. Velký import pusť se zastaveným serverem,
databázi si po dobu zápisu drží pro sebe. Na serveru z `install.sh` ho spusť pod uživatelem služby:
`sudo -u kachana kachana import dump.sql --uploads uploads`.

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
    ├── internal/markup            >>odkazy, @zmínky, :reakce: a greentext na bezpečné HTML
    ├── internal/push              notifikace a instalace na plochu, viz internal/push/README.md
    ├── internal/media             kontrola a překódování obrázků
    ├── internal/video             kontrola videí a odstranění metadat, bez převodu
    ├── internal/auth              hesla, tokeny, limit pokusů
    ├── internal/i18n              všechny texty, cs.json a en.json
    ▼
internal/store                     jediný přístup k datům
    ├── internal/feed              pořadí postů ve feedu
    ├── internal/bordimport        čtení dumpu z BORDu
    │
    ▼
datová složka: kachana.db (SQLite), uploads/, kachana.conf
```

- Autora anonymního postu zná jen `store`. Do šablony ho pustí jediné místo, `viewPost` v `internal/web/posts.go`,
  a to jen adminovi.
- Kdo reagoval na post, se neukazuje nikomu, jen počet a vlastní reakce. Jinak by se dal odhadnout anonymní autor.
- Feed (`internal/web/feed.go`, `static/feed.js`) řadí `internal/feed`: jen první posty threadů, nejdřív neviděné, pak ostatní a pořád dokola.
  Za viděný se počítá post, který byl na obrazovce aspoň 0,8 sekundy. Kurzor je zašifrovaný, protože obsahuje počítadlo
  společné všem a prozradil by, kdy je na webu někdo další.
- Otevřený thread se aktualizuje přes SSE (`internal/web/live.go`). Každé spojení si po změně samo vykreslí thread
  stejně jako stránka pro daného člověka a pošle jen rozdíly. Konec přihlášení spojení ukončí.
- Výchozí reakce jsou v `internal/store/reactions`. Do instance se nahrají jednou, dál je spravuje admin.
- Nahraný obrázek se vždy překóduje, takže v něm nezůstane EXIF ani GPS. Soubory se vydávají jen přihlášeným.
- Video MP4 a WebM se nepřevádí, jen zkontroluje a zbaví metadat. Originál leží jen v dočasném souboru beze jména,
  takže zmizí i při pádu. Náhled vyrobí prohlížeč při nahrávání. Limit velikosti nastaví admin v části Instance.
- Migrace databáze jsou v `internal/store/migrations` a běží při startu.
- Zálohu, obnovu a update dělá `internal/ops`, který o zbytku Kachany nic neví. Smlouvu mezi nimi popisuje jeho `doc.go`.
- Instalaci zkouší v jednorázových kontejnerech `scripts/test-install.sh` (logika skriptu, čtyři distribuce) a
  `scripts/test-install-real.sh` (skutečná Kachana, záloha, vadný update a certifikát od testovací autority Pebble).
- Maskot je jeden soubor, `internal/web/static/mascot.svg`. Stačí obrys na průhledném pozadí (SVG nebo PNG),
  obarví se podle motivu.

Co je v plánu, popisuje [SPEC.md](SPEC.md). Font [Geist](https://github.com/vercel/geist-font) je pod licencí SIL OFL,
její text je v `internal/web/static/Geist-OFL.txt`.
