# Kachana: spec v1

Stav: návrh ke schválení, 2026-12-31

Soukromý imageboard pro partu kamarádů. Jedna instance = jedna parta, vstup jen na pozvánku.
Nástupce projektu BORD. Název: kachna + chan (jako 4chan), logo je debilní kachna.

Slogan: *Easy private social media for your friends.*

## Hotovo když

1. Na čistém Debianu/Ubuntu jeden příkaz a průvodce v prohlížeči dovedou až k běžící instanci s HTTPS a k odkazu na pozvání.
2. Pozvaný člověk z mobilu projede feed, pošle obrázek anonymně i pod jménem, odpoví přes `>>číslo` a přijde mu notifikace na odpověď.
3. `kachana backup`, `restore` a `update` projdou bez ztráty dat a import z BORDu převede uživatele, boardy, thready i odkazy mezi posty.

## Co je ve v1

### Lidé
- Pozvánka odkazem: platnost a počet použití nastaví admin nebo moderátor. Bez pozvánky je vidět jen přihlášení.
- Účet: jméno, heslo, profilovka, bio. E-mail se nesbírá. Zapomenuté heslo řeší admin jednorázovým odkazem.
- Role: admin (vše), moderátor (mazání, zamykání, bany, pozvánky), uživatel.

### Boardy a thready
- Boardy v kategoriích, katalog, thready s bumpem, `>>odkazy` s náhledem, greentext.
- Board má limit živých threadů. Přebytečné spadnou do archivu: jdou číst a objevují se ve feedu, ale nejde do nich psát. Nic se samo nemaže.
- Autor může smazat vlastní post. Nové odpovědi v otevřeném threadu naskakují živě.

### Anonymita
- U každého postu volba: jméno, nebo anonym. Výchozí volbu má uživatel v nastavení.
- Anonym má v rámci jednoho threadu stálé označení (např. „Anonymní kachna 3“), v jiném threadu jiné.
- Admin autora vidí, moderátor ne. Pravidla instance to všem otevřeně říkají.
- Autor anonymního postu nesmí uniknout přes HTML, API, notifikace, profil ani počítadla.

### Feed (doomscroll)
- Jeden post na obrazovku, swipe nahoru na další. Na desktopu kolečko a šipky.
- Míchá nové posty, aktivní thready a náhodné starší posty. Nejdřív to, co uživatel neviděl; pak staré, takže feed nikdy neskončí.
- Obrázek, video (spouští se ztlumené) i samotný text velkým písmem. Reakce, odpověď a přechod do threadu přímo z feedu.

### Média
- Obrázky JPEG, PNG, WebP, GIF. Zmenší se a odstraní se z nich EXIF včetně GPS.
- Video MP4 a WebM bez převodu, s limitem velikosti. Formát, který prohlížeč nepřehraje, se odmítne s vysvětlením.
- Soubory jsou dostupné jen přihlášeným.

### Reakce
- Rozhraní nikde nepoužívá systémová emoji.
- Reakce jsou jen vlastní obrázky instance. Admin je nahraje (PNG, WebP, GIF), pojmenuje, seřadí a může je vyřadit,
  aniž by zmizely staré reakce.
- Stejnou sadu jde psát do postů jako `:nazev:`.
- Nová instance dostane malou vlastní výchozí sadu. Obrázky leží v datech instance, prohlížeč nic nenačítá z cizího API.
- Hromadný import z cizí služby není ve v1.

### Mobil
- PWA: ikona na ploše, fullscreen, push notifikace na odpovědi a zmínky, volitelně na nové thready.
- Na iPhonu push funguje až po přidání na plochu. Appka to při zapínání notifikací vysvětlí.

### Customizace
| Admin pro instanci | Uživatel pro sebe |
|---|---|
| název, logo, ikona appky, maskot | accent barva |
| výchozí accent a motiv | tmavý / světlý / podle systému |
| boardy, kategorie, reakce | první obrazovka: feed, nebo boardy |
| pravidla, jméno anonyma | které notifikace chodí |
| vlastní CSS | |

**Přejmenování instance:** Kachana je jen výchozí název. Admin ho nastaví v průvodci a kdykoliv změní v nastavení.
Nový název, logo a ikona platí všude: hlavička, přihlášení, titulek stránky, pozvánky, notifikace, PWA na ploše.
Jméno anonyma se mění zvlášť, takže z „Anonymní kachna“ může být cokoliv. Kachana zůstane jen v příkazech na serveru
a v malém odkazu na projekt v nastavení. Už nainstalovaná ikona na ploše se může přejmenovat až po novém přidání.

Jazyk rozhraní: čeština a angličtina.

## Vzhled

Směr Vercel / Linear: neutrální škála, linky 1 px, font Geist, hustý layout, téměř bez stínů.
Accent jen na odkazy, aktivní prvky, hlavní tlačítko, greentext a chocholku kachny. Zvolené barvě se upraví světlost, aby zůstala čitelná.
Bez gradientů, záře, ozdobných karet a sloganů v rozhraní. Ve feedu UI ustupuje obsahu.

**Maskot:** na hlavní stránce stojí vedle názvu velký pták, jako kdysi holka na 4chanu. Nakreslí ho majitel,
jen obrys na průhledném pozadí (SVG, nebo velké PNG). Obrys se obarví podle motivu: tmavý na světlém, světlý na tmavém.
Do té doby je tam jednoduchý dočasný obrys, který jde vyměnit záměnou jednoho souboru.
Admin může na své instanci nahrát vlastního maskota (obrys k obarvení, nebo hotový barevný obrázek), nebo ho vypnout.

## Architektura

```
mobil / prohlížeč (PWA)
        │ HTTPS
        ▼
  kachana (jedna Go binárka)
  ├─ HTTPS certifikát (Let's Encrypt)
  ├─ web: HTML ze serveru + trocha JS
  ├─ živé odpovědi (SSE), push (Web Push)
  └─ CLI: install, backup, restore, update, import
        │
        ▼
  složka s daty: SQLite + uploads + config
```

- Go, protože dá jednu binárku bez závislostí. SQLite, protože na partu lidí stačí a záloha je kopie složky.
- HTML ze serveru místo SPA. JS jen pro feed, živé odpovědi, náhledy a push.
- Hesla argon2id, session v HttpOnly cookie, ochrana proti CSRF, limit pokusů o přihlášení.
- Migrace databáze běží při startu.

## Instalace a provoz

- Instalační příkaz stáhne binárku, ověří checksum, založí systémového uživatele a systemd službu a zeptá se na doménu.
- Průvodce v prohlížeči je chráněný jednorázovým kódem z terminálu: název, logo, barva, admin, boardy, volitelně import.
- `update` nejdřív udělá zálohu a při neúspěšném startu se vrátí k předchozí verzi.
- Adresa, port, datová složka a veřejná URL jdou nastavit přepínačem, proměnnou prostředí i souborem v datové složce
  (v tomhle pořadí přednosti). Výchozí je naslouchání jen na localhostu.
- Instalace se zeptá na port a nabídne výchozí. Port jde změnit i později příkazem. Režimy:
  - **Vlastní HTTPS** na portech 80 a 443, certifikát si Kachana vyřídí sama.
  - **Vlastní port za reverse proxy**, HTTPS řeší proxy.
  - **Jen lokální síť** přes HTTP.
- U vlastního portu instalace upozorní, že automatický certifikát potřebuje zvenku dostupný port 80 nebo 443
  a že bez HTTPS nefunguje PWA s notifikacemi.
- Instalace funguje i uvnitř už existujícího kontejneru, bez systemd a bez dalšího Dockeru. Když systemd chybí,
  nainstaluje binárku a data a vypíše příkaz, kterým se Kachana spustí na popředí.
- Appka se na SIGTERM korektně ukončí a loguje na stdout.
- Docker image je volitelná možnost, ne hlavní cesta.

## Import z BORDu

- Vstup: SQL dump a volitelně složka `uploads`. Bez ní se u postů zobrazí chybějící obrázek.
- Převádí se kategorie, boardy, posty, uživatelé, role, bany a bio. Staré posty zůstanou pod jmény, jak byly.
- **Hesla se nepřevádějí.** Starý sloupec má 32 znaků, což odpovídá slabému hashi. Každý si účet převezme přes osobní odkaz od admina.
- Čísla postů se zachovají, aby fungovaly staré `>>odkazy`.
- Skutečná záloha nikdy nepatří do repa. Testy používají vymyšlená data.

## Není ve v1

Síň slávy s hlasováním, týdenní souhrn, „před rokem“, zvláštní pravidla boardů, oblíbené boardy, nativní appka.

Neplánuje se: friends list, chat 1:1, federace, placený cloud, pluginy.

## Postup

1. **Základ:** účty, pozvánky, role, boardy, thready, anonymita, obrázky, vzhled.
2. **Feed a mobil:** doomscroll, video, reakce, živé odpovědi, PWA a push.
3. **Provoz:** instalace, průvodce, záloha, update, customizace, Docker.
4. **Import z BORDu** a první nasazení pro kamarády.

Po každém kroku je co spustit. Před nasazením proběhne kontrola bezpečnosti, protože jde o hesla a data jiných lidí.

## Otevřené

- Záloha BORDu: kde leží a jestli obsahuje obrázky. Blokuje až krok 4.
- VPS a doména. Blokuje až první nasazení.
- Licence. Blokuje až zveřejnění.
