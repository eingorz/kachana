# internal/push

Web Push a PWA. Balíček zná jádro jen přes rozhraní `Store`; hotová implementace `SQLStore` čte tabulky
`users`, `sessions`, `posts` a přidává vlastní ze `schema.sql`. Ukázka: `go run ./internal/push/demo`.

## Připojení k jádru

1. **Migrace:** zkopírovat `schema.sql` jako další soubor v `internal/store/migrations/`.
2. **Store:** `func (s *Store) Push() push.Store { return &push.SQLStore{DB: s.db, Now: s.Now} }`
3. **Start:** `push.New(ctx, push.Config{Store: st.Push(), Instance: …, PublicURL: cfg.PublicURL, Log: lg})`,
   při ukončení serveru `Close()`. `Instance` vrací `Name, AnonName, Lang, Accent, Theme` ze `store.Settings`.
   Vlastní ikony instance jdou do `Icons` a musí se načíst bez přihlášení.
4. **CSP:** přidat `manifest-src 'self'`, jinak `default-src 'none'` manifest zablokuje.
5. **Veřejné cesty:** `h := svc.Public(); for _, p := range push.PublicPaths { mux.Handle(p, h) }`
6. **Šablony:** `svc.Head(ctx, page)` do `<head>` každé stránky včetně přihlášení, `svc.Settings(ctx, page)` do nastavení.
   Nepřihlášený má `UserID` 0. `Lang` a `Theme` jsou výsledné hodnoty pro uživatele.
   Prvky se skrývají atributem `hidden`; styl, který jim nastaví `display`, potřebuje i `[hidden] { display: none !important }`.
7. **Cesty pro přihlášené**, za kontrolou CSRF a limitem velikosti (`serve` obojí dělá):

   | Cesta | Volání |
   |---|---|
   | `POST /push/subscribe` | `HandleSubscribe(w, r, auth.HashToken(cookie))` |
   | `POST /push/unsubscribe` | `HandleUnsubscribe(w, r)` |
   | `POST /push/test` | `HandleTest(w, r, user.ID)` |
   | `POST /push/prefs` | `HandlePrefs(w, r, user.ID)`, vrací na `/settings#push` |

8. **Nový post:** po úspěšném `CreateThread` a `CreateReply` zavolat `svc.Notify(push.Event{…})`. Neblokuje.
   `Quoted` je `markup.Refs(body)`, `AnonNumber` je `Post.AnonNumber`. `AuthorID` slouží jen k vynechání autora.

Odběr visí na řádku v `sessions`, takže odhlášení, ban i změna hesla ho smažou samy. `push.js` navíc při odeslání
formuláře s `action="/logout"` zruší odběr i v prohlížeči.

## Ikony

Dočasné. Stačí nahradit PNG v `pwa/icons/`, nebo upravit SVG a spustit `go generate ./internal/push` (potřebuje `rsvg-convert`).

## Chování

- Odpověď = post cituje `>>číslo` příjemce, nebo je v threadu, který příjemce založil. Nikdo nedostane dvě a autor postu žádnou.
- Fronta je v paměti, restart ji zahodí. Nejvýš 6 pokusů během zhruba 20 minut, `Retry-After` se dodrží do 1 hodiny.
- Klíč VAPID je v databázi. Kdo ho ztratí, přijde o všechny odběry, takže patří do zálohy.
- Endpoint smí jen na port 443.
