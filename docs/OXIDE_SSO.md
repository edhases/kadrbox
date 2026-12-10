# Oxide SSO: вхід через єдиний акаунт Oxide

Oxide Film інтегровано в екосистему **Oxide SSO** (`auth.oxideteam.pp.ua`,
PocketBase). Користувач входить одним акаунтом на всі сервіси Oxide; окремий
пароль фільму не потрібен. Повний опис провайдера — у репозиторії `sso`
(`SSO_INTEGRATION_GUIDE.md`); тут — тільки фільмова інтеграція.

## Як влаштовано

```
Flutter (Windows/Android/Linux)
  │ 1. open https://auth.oxideteam.pp.ua/?client_id=oxide_film
  │           &redirect_uri=http://127.0.0.1:<port>/callback&state=<nonce>
  ▼
Портал Oxide SSO (браузер користувача) ── логін/реєстрація/OAuth там
  │ 2. redirect → 127.0.0.1:<port>/callback#token=<PB JWT>&state=<nonce>
  ▼
Loopback-міст у застосунку (HttpServer на 127.0.0.1)
  │    фрагмент не долітає до сервера, тож перший хіт віддає bridge-сторінку,
  │    яка перечитує #token JS-ом і робить /callback?token=…&state=…
  │ 3. перевірка state == nonce
  ▼
POST https://film.oxideteam.pp.ua/api/v1/auth/sso {token}
  │ 4. бекенд інтроспектить: POST {SSO_URL}/api/collections/users/auth-refresh
  │    (401 = токен мертвий/відкликаний/користувача заблоковано)
  ▼
Бекенд фільму: акаунт за oxide_id → за email → новий; лінк oxide_id;
verified з PocketBase переноситься в is_verified
  │ 5. звичайна пара film access+refresh (як Google/Discord/Telegram)
  ▼
Застосунок: sync історії/обраного, Watch Party — без змін
```

Чому не «просто слати PB-токен усюди»: PocketBase-токен короткоживучий і
ротується через auth-refresh, а всі фільмові сесії (refresh у Redis, sync,
тікети Watch Party) уже побудовані на власному JWT. Обмін на вході — єдина
точка контакту, далі працює існуюча машина сесій.

## Що в коді

| Де | Що |
|---|---|
| `backend/config/config.go` | `SSO_URL` (дефолт `https://auth.oxideteam.pp.ua`); http дозволено лише для localhost |
| `backend/internal/transport/http/auth_sso.go` | `POST /api/v1/auth/sso {token, link_token?}`: інтроспекція, resolve/link акаунту, `respondWithTokens` |
| `backend/internal/repository/postgres/user_repo.go` + міграція `000012` | колонка `users.oxide_id` (partial unique index), `GetUserByOxideID/LinkOxideID/UnlinkOxideID` |
| `backend/internal/transport/http/auth_handler.go` | `UnlinkProvider` приймає `oxide_sso` |
| `frontend/lib/core/config/app_config.dart` | `ssoBaseUrl`, `ssoClientId = oxide_film` |
| `frontend/lib/data/services/kadrbox_server_service.dart` | `signInWithOxideSSO()` (loopback + bridge + state), `signInWithOxideSSOToken()` |
| `frontend/lib/data/services/auth_service.dart` | `socialSignIn('oxide_sso')`, link через `link_token`, `oxide_id` у linked providers |
| UI | кнопка «Увійти через Oxide SSO» на екрані входу; плитка «Oxide SSO» у профілі |

Поведінка помилок (`POST /auth/sso`): без `token` → 400; PB відхилив токен →
401; SSO недосяжний → 502; SSO не налаштовано (`SSO_URL` порожній) → 503;
той самий SSO-id уже лінкнутий до іншого локального акаунту при явному
лінкуванні (`link_token` валідний film-JWT) → 409.

## Операційне налаштування (Dokploy)

1. **Портал**: клієнт `oxide_film` у колекції `sso_clients` PocketBase має
   містити серед `redirect_uris`:
   - `https://film.oxideteam.pp.ua/` (існує)
   - `http://127.0.0.1:*` — loopback-редирект нативного застосунку
     (порт випадковий, тому wildcard-префікс; портал матчить саме так)
   - `http://localhost:*` — запасний варіант для середовищ без IPv4-loopback
2. **Бекенд фільму**: `SSO_URL` у env стека Dokploy (дефолт у коді —
   продакшн-адреса, тож без env нічого не ламається; явний env потрібен
   лише для стейджу/локальних тестів).
3. **Деплой**: збірка образу — GitHub Actions `docker-publish.yml`
   (`latest` тільки з `main`), редеплой compose `film` у Dokploy.

## Перевірка

- Юніт/інтеграційні: `go test ./internal/transport/http/ -run TestSSOAuth`
  (створення, вхід за oxide_id, лінк за email, link_token + 409 на другий
  claim, відхилені токени, 502/503).
- Жива перевірка після деплою:
  ```bash
  # недійсний токен має дати 401 (не 500 і не 200):
  curl -s -X POST https://film.oxideteam.pp.ua/api/v1/auth/sso \
    -H 'Content-Type: application/json' -d '{"token":"bad"}'   # → 401
  curl -s https://film.oxideteam.pp.ua/healthz                  # → ok
  ```
  Повний E2E (реальний вхід у портал) — кнопка в застосунку; тестовий
  акаунт не створювати без потреби: лінк за email мовчки приєднає SSO-вхід
  до існуючого локального акаунту з тією самою поштою.

## Безпека

- Паролі SSO застосунок і фільмовий бекенд **ніколи не бачать** — лише
  короткоживучий PB-токен з фрагмента редиректу, який після обміну
  застосунок не зберігає (зберігається film-пара).
- `state` генерується клієнтом (`Random.secure`), звіряється перед обміном;
  підроблений редирект без правильного state токен не обміняє.
- Інтроспекція — авторитетна: заблокований/відкликаний у PocketBase
  користувач не увійде, навіть якщо його film-refresh ще живий
  (film-refresh для SSO-акаунтів живе своїм життям — це навмисно той самий
  ризик, що й у Google-входу; повне відкликання = видалення film-акаунту).
- `SSO_URL` лише https (крім localhost): токен їде до нього Bearer-заголовком.
