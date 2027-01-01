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
- Na přihlášení jde vložit odkaz na pozvánku s jakoukoliv adresou, nebo jen kód. Registrace se otevře na adrese, kde člověk
  právě je. Neplatná pozvánka to řekne a nabídne totéž, přihlášenému člověku se pozvánka nespotřebuje.
- Účet: jméno, heslo, profilovka (čtvercový výřez si vybere v prohlížeči), bio. E-mail se nesbírá. Zapomenuté heslo řeší admin jednorázovým odkazem.
- Role: admin (vše), moderátor (mazání, zamykání, bany, pozvánky, nahlášené posty), uživatel.

### Správa
- Jedno místo se záložkami: Přehled, Statistiky, Nahlášené, Uživatelé, Pozvánky, Boardy, Reakce, Instance, Záznam. V menu je jeden odkaz.
  Moderátor vidí prvních pět, ostatní mu server odmítne.
- **Přehled** jsou počty lidí, postů, threadů a otevřených nahlášení. Admin navíc vidí místo na disku, verzi a poslední zálohu
  v datové složce. Zálohy uložené jinam appka nezná a říká to. Záloha, obnova a aktualizace se spouští jen v terminálu.
- **Statistiky** za 7 dní, 30 dní, rok a vše: posty a thready v čase, podle boardů, dnů a hodin, nejživější thready, reakce, soubory
  a nahlášení. Počítají se jen z toho, co už v databázi je, v časovém pásmu serveru a bez smazaných postů. Časové údaje jsou sloupcové
  grafy po dnech, týdnech, měsících nebo letech, kreslené na serveru v SVG; přesnou hodnotu ukáže najetí, klepnutí i klávesy. Nejaktivnější lidi,
  podíl anonymních postů a přírůstek souborů vidí jen admin. Počet píšících lidí u moderátora je jen z podepsaných postů.
- **Nahlášení:** kdokoliv přihlášený nahlásí post s krátkým důvodem, každý post jednou, nejvýš 20 za hodinu. Moderátor post smaže,
  nebo nahlášení zavře. Smazání postu jakoukoliv cestou nahlášení vyřídí a smaže jeho důvod.
- **Záznam zásahů** vidí jen admin: kdo co smazal, zamkl, zabanoval nebo změnil ve správě. Není v něm heslo, token, text postu
  ani autor smazaného postu. Příkazy na serveru se nezapisují.

### Boardy a thready
- Thread vždy začíná obrázkem nebo videem, hlídá to server. Odpovědi být bez souboru můžou. Staré a naimportované thready bez
  obrázku fungují dál.
- Boardy a kategorie se řadí přetažením za úchyt, myší i prstem, nebo šipkami. Uloží se to hned, jde to vrátit a změnu
  od jiného admina to nepřepíše. Nový board potřebuje jen název, adresa se z něj doplní. Smazat jde jen prázdný board a
  prázdná kategorie. Bez JavaScriptu jsou místo úchytu tlačítka nahoru a dolů. Stejně se řadí reakce a boardy v průvodci.
- Boardy v kategoriích, katalog, thready s bumpem, `>>odkazy` s náhledem, greentext.
- Po napsání `@` se u kurzoru nabídnou lidé podle jména. Pořadí je jen podle shody a abecedy, aby nenapovídalo, kdo píše anonymně.
- Board má limit živých threadů. Přebytečné spadnou do archivu: jdou číst a objevují se ve feedu, ale nejde do nich psát. Nic se samo nemaže.
- Autor může smazat vlastní post. Nové odpovědi v otevřeném threadu naskakují živě.

### Anonymita
- U každého postu volba: jméno, nebo anonym. Výchozí volbu má uživatel v nastavení.
- Anonym má v rámci jednoho threadu stálé označení (např. „Anonymní kachna 3“), v jiném threadu jiné.
- Admin autora vidí, moderátor ne. Pravidla instance to všem otevřeně říkají.
- Autor anonymního postu nesmí uniknout přes HTML, API, notifikace, profil, počítadla ani nahlášení. Nahlásit jde i vlastní
  post a chová se to stejně jako u cizího.
- Kdo post nahlásil, vidí jen admin. Moderátor vidí důvod a čas.

### Feed (doomscroll)
- Jeden post na obrazovku, swipe nahoru na další. Na desktopu kolečko a šipky.
- Zatím ukazuje jen první posty threadů, i těch z archivu. Odpovědi zůstávají v threadu, na obrazovce je jejich počet
  a přechod do threadu. Filtr je na jednom místě (`shown` v `internal/feed/sql.go`), aby šly odpovědi později vrátit.
- Míchá nové thready, aktivní thready a náhodné starší thready. Nejdřív to, co uživatel neviděl; pak staré, takže feed nikdy neskončí.
- Obrázek, video (spouští se ztlumené) i samotný text velkým písmem. Reakce, odpověď a přechod do threadu přímo z feedu.

### Média
- Obrázky JPEG, PNG, WebP, GIF. Ukládají se v plném rozlišení, otočené podle EXIF a bez EXIF včetně GPS.
  Vedle nich je malý náhled. Limit je 20 MB, 50 megapixelů a 64 MB po novém zakódování.
- Video MP4 a WebM bez převodu, s limitem velikosti. Formát, který prohlížeč nepřehraje, se odmítne s vysvětlením.
- Soubory jsou dostupné jen přihlášeným.

### Reakce
- Rozhraní nikde nepoužívá systémová emoji.
- Reakce jsou jen vlastní obrázky instance. Admin je nahraje (PNG, WebP, GIF), pojmenuje, seřadí a může je vyřadit,
  aniž by zmizely staré reakce.
- Stejnou sadu jde psát do postů jako `:nazev:`.
- Nová instance dostane malou vlastní výchozí sadu: silný obrys, pár barev, žádné žluté obličeje.
  Hlava ptáka ve čtyřech náladách, vejce, jednička a pětka červeně a řízek. Obrázky leží v datech instance, prohlížeč nic nenačítá z cizího API.
- Obrázek se před nahráním ořízne stejně jako profilovka, nebo se vloží celý. Animovaný GIF se ořízne ve všech snímcích,
  animovaný WebP jde vložit jen celý.
- Admin stáhne všechny reakce v jednom zipu (`emotes.json` a složka `images/`) a naimportuje ho jinde. Před uložením vidí, co je nové,
  stejné, v kolizi a chybné. Nic se nemaže, balíček s chybou se neuloží vůbec. Formát popisuje `docs/emotes.md`.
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

**Nahrané věci:** PNG, WebP a JPEG, vždy překódované, SVG ne. Leží v databázi (tabulka `brand`), takže jsou v záloze,
a jsou vidět i bez přihlášení kvůli přihlašovací stránce a ikoně na ploše.

**Vlastní CSS** je samostatný soubor a smí odkazovat jen na adresy téhož serveru. Stránka `/admin/instance` a přihlášení,
které na ni vede, ho nikdy nenačtou. Na serveru ho vypne `kachana css off`.

Jazyk rozhraní: čeština a angličtina.

## Vzhled

Černá, písmo stroje a obrázky. Je to imageboard, takže rozhraní drží ticho a barvu nesou fotky.

- **Pozadí** tmavého motivu je čistě černé `#000`, světlého skoro bílé `#fafaf6`. Tmavý je výchozí pro nové instance.
- **Písmo** je všude Geist Mono. Syne ExtraBold má jen název instance: velký na hlavní stránce, malý v liště.
  Obě písma jsou přibalená v binárce i s licencemi.
- **Tvary:** ostré rohy. Linky 1 px tvoří mřížku: `--line` mezi oblastmi, slabší `--row` mezi řádky a položkami uvnitř oblasti.
  Vedou od kraje ke kraji svého sloupce, navazují na sebe a nikdy nejsou dvě vedle sebe. Žádná záře, stíny, gradienty ani
  rámečky v rámečcích.
- **Vybraná nebo aktuální věc** je plný blok v obrácených barvách. Aktivita se kreslí jako svislé čárky.
- **Accent** nese odkazy, zkratky boardů, hlavní tlačítko a chocholku kachny. Zvolené barvě se upraví světlost, aby text
  měl v obou motivech kontrast aspoň 4,5:1. Greentext je vždy zelený.
- **Fotky** se nikde neořezávají, jen zmenší, a malé se nezvětšují. První obrázek threadu je ve své velikosti, menší je jen tehdy,
  když by se nevešel do sloupce. Hodně vysoký stojí až pod textem. Obrázky v odpovědích a v seznamech
  postů se vejdou do 264 × 176 px, na mobilu do šířky displeje a výšky 260 px; kliknutí je zvětší. Jinak se fotky nijak neupravují. Rozpad na pixely existuje jen na pozadí za otevřeným Ctrl K.

**Hlavní stránka:** pták a název, pod nimi boardy, aktivní thready a náhled vybraného threadu.
**Board:** katalog velkých čtverců, vedle něj výpis threadů a archiv.
**Thread:** první post zůstává vlevo na očích, odpovědi se posouvají vpravo, psaní je dole.
**Mobil:** místo horní lišty je spodní: feed, boardy, hledat, nový, já.

**Nápis:** velký nápis na hlavní stránce je název instance, vlastní text, nebo nahraný obrázek. Vlastní text mění jen hlavní stránku a lištu,
titulek, notifikace a ikona na ploše se řídí názvem. Nahraný obrázek se při přepnutí na text neztratí.

**Název** se vejde i dlouhý: rozdělí se až na tři řádky a zmenší. Šířky znaků jsou v `internal/web/wordmark.go`.

**Maskot:** vedle názvu stojí jako výchozí logo Kachany, stejné jako v liště a v ikoně appky. Tvar má jediný zdroj,
`internal/web/static/mark.svg`; vkládá se do stránky a obarví se podle motivu.
Admin může na své instanci nahrát vlastního maskota (obrys k obarvení, hotový barevný obrázek, nebo obrázek, který se v jednom z motivů invertuje), nebo ho vypnout.
Stejné volby má logo. Ve kterém motivu se obrázek převrátí, pozná server: tmavá kresba v tmavém, světlá ve světlém. U neprůhledného
obrázku rozhoduje pozadí, takže černá na bílém je v tmavém motivu bílá na černém. Admin to může přehodit.

### Ctrl K

- Hledá thready, posty a boardy podle textu, bez ohledu na velikost písmen a diakritiku. Číslo postu vede rovnou na něj.
- Nabízí příkazy: nový thread, feed, psát jako anonym, nastavení, u moderátora a admina i správu.
- **Podle autora se nehledá** a výsledky autora neukazují, ani u postů pod jménem. Jinak by šlo zjistit, kdo psal anonymně.
- Na mobilu se otevírá ze spodní lišty. Bez JavaScriptu je z něj obyčejná stránka `/search`.

### Klávesy

Šipky fungují na všech stránkách stejně. Nahoru a dolů vybírají položku: thread, post, výsledek hledání, řádek nastavení
i správy. Vlevo a vpravo chodí po záložkách, obdobích statistik a boardech v horní liště, v katalogu po kartách; stránku
otevře až Enter. U řádku s formulářem vstoupí Enter do prvního pole a Esc se vrátí. Smazat ani zabanovat řádek šipkou
ani Enterem nejde. Položka vyšší než okno se nejdřív doposouvá. Stránky jen s textem se posouvají jako obvykle. Spodní
lišta ukazuje jen klávesy, které právě fungují.

Enter otevřít, R odpovědět, N nový thread, G feed, A jméno / anonym, ? nápověda, Esc zpět. V odpovědi
Ctrl Enter odešle a Tab přejde na volbu jména. Při psaní do pole klávesy nefungují a zkratky prohlížeče zůstávají, kromě
Ctrl K a uvnitř něj Ctrl J (skok na příkazy). Všechno jde i myší a dotykem, na dotykovém zařízení se nápověda neukazuje.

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
- Průvodce v prohlížeči: účet admina chráněný jednorázovým kódem z terminálu, pak název a vzhled, maskot, boardy
  a pozvánka. Kód přestane platit založením účtu, zbytek jde dokončit později po přihlášení. Import z BORDu se pouští
  příkazem, průvodce ho ukáže.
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
