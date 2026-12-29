# Contract suite (`contract/`)

The black-box wire-contract suite: PLAN §4 layer 1, Phase 0 items 2 (harness) and 4 (freeze
the wire contracts).

- It is written in **Go** and speaks only HTTP and MQTT to a target. It never imports
  `internal/`. The same tests run against the legacy Python stack and against `jarvisd`.
- **A test only counts once it passes against Python.** After that it is the oracle for Go.
- It freezes **shapes, not data**: status codes, JSON key sets and types, and the exact error
  `detail` strings that clients branch on. Ids, tokens and timestamps are matched by type.
- Every file has the `contract` build tag, so a plain `go test ./...` skips the package.

The ordinary node-preferences API is **jarvisd-only**: `TestCCPlainNodeConfig`
freezes GET/PATCH `/api/v0/nodes/{id}/node-config` and POST `node-config/basic`,
the verified MQTT commands and their sanitized responses. It exercises household
isolation and secret exclusion without provisioning K2. Python nodes continue to
use the existing send-only update command.

Simple routines are **jarvisd-only**: `TestCCSimpleRoutines` freezes mode/instruction
fields, list capabilities, sync nudges, current-node projection, old-node and disabled
sentinels, and old-client edit protection. The Advanced routine MQTT contract remains
in `TestCCMQTTCatalogue/routine_sync_and_run_now`.

The check-in's settings are **jarvisd-only**: `TestCCCheckin` freezes
`GET/PUT /api/v0/mobile/household/{household_id}/checkin` (`sources`, `start_hour`,
`end_hour`) and the 400 for hours out of order (docs/autonomy/ALWAYS-ON.md).

Boards are **jarvisd-only**: `TestCCBoards` freezes
`GET/POST /api/v0/mobile/household/{household_id}/boards`, `PUT/DELETE …/boards/{board_id}`
and `PUT …/board-selection` (the board and tile shapes, the 400 for a tile size its type
doesn't take, Favorites can't be deleted) (docs/BOARDS.md).

Conversations are **jarvisd-only**: `TestCCConversations` freezes
`GET /api/v0/mobile/household/{household_id}/conversations` (`{conversations: [{id, node_id,
first_user_text, started_at, last_at, open}], next_before}`) and the 404 `Conversation not found`
of `GET …/conversations/{conversation_id}` (docs/autonomy/ALWAYS-ON.md G3). The mobile chat SSE
stream has no contract test; its `done` gains an optional `tools_changed` (same doc).

Sealed secret writes are **jarvisd-only**: `TestCCSealedSecrets` freezes
`POST /api/v0/nodes/{node_id}/secrets/sealed` (409 before the node has a pinned key, 422 on a bad
body, 201 `{id, node_id, config_type, status, created_at}`), the `sealed` envelope a
`settings:sealed` item carries in `GET …/config/pending` (`{package, request_id, keys, enc, user_id,
admin}`; `admin`: the sender is a household admin or owner, or a superuser, and only then does the node
store a household-wide key; an envelope without it counts as a member's), and `PUT`/`GET …/secrets/status`
(204; `{node_id, has_key, updated_at, packages}`) (docs/SETUP-PARITY.md build item 2).

The add-on's Secrets page is **jarvisd-only**: `TestCCAddonSetup` freezes
`POST /api/v0/nodes/{node_id}/packages/{package}/setup` (`{draft?}`) and `…/check` (`{request_id?}`):
403 for someone outside the home, 422 on a bad body, and a 200 `{ok: false, code: "no_answer", error}`
when the device is off. With the device on they relay its answer, `{ok, name, title, fields, sign_ins,
setup_guide, example}` and `{ok, state, message}` ([cc/12](../cc/12-packages-and-command-data.md) §3.4a;
build item 3). `GET /admin/nodes` rows gain `connected`.

LAN discovery is **jarvisd-only**: `TestCCLANDevices` freezes
`GET /api/v0/households/{household_id}/lan-devices` (rows of `kind`, `name`, `address`,
`port`, `service`, plus an optional `error` when jarvisd can't listen for mDNS; still 200)
(docs/SIMPLE-SETUP.md N12). The same test checks that speaker setup through jarvisd
(`GET …/lan-devices/speaker`, `POST …/speaker/provision`, `GET …/speaker/status`) refuses
with 404 an address it did not hear announce `_jarvis-setup._tcp`.

## Running

```sh
cp .contract.env.example .contract.env   # gitignored; fill in the values
scripts/contract.sh                      # all tests, verbose
scripts/contract.sh -run 'TestAuth|TestConfig'
```

The script sources `.contract.env` (or `$JARVIS_CONTRACT_ENV_FILE`) and runs
`GOTOOLCHAIN=local CGO_ENABLED=0 mise exec go@1.27 -- go test -tags contract -count=1 ./contract/... -v`.
Extra arguments are passed to `go test`. A full run against the MBP takes about 30 s.

Tests skip with a message when the environment they need is missing. With no
`JARVIS_CONTRACT_HOST` set, every test skips.

### Environment

| Variable | Required | Meaning |
|---|---|---|
| `JARVIS_CONTRACT_HOST` | yes | Host or IP of the stack under test, e.g. the MBP's LAN address. **Never prod.** |
| `JARVIS_CONTRACT_IMPL` | for jarvisd | `python` (default) or `jarvisd`. Tests for behaviour jarvisd deliberately changes (`// LEGACY-BUG:`) branch on it. |
| `JARVIS_CONTRACT_AUTH_ADMIN_TOKEN` | for fixtures | jarvis-auth's master admin token (`JARVIS_AUTH_ADMIN_TOKEN` on the target). Without it, every test that needs a user, app or node skips. |
| `JARVIS_CONTRACT_APP_ID` / `JARVIS_CONTRACT_APP_KEY` | no | Reuse an existing app client instead of minting a throwaway one. |
| `JARVIS_CONTRACT_SKIP` | no | Comma list of listeners the target doesn't run (`config,auth,logs,command-center,llm,whisper,tts,notifications,recipes,ocr,admin`). |
| `JARVIS_CONTRACT_PORT_<LISTENER>` | no | Port override per listener. Dashes become underscores, e.g. `JARVIS_CONTRACT_PORT_COMMAND_CENTER=17703`. |
| `JARVIS_CONTRACT_SCHEME` | no | `http` (default) or `https`. |
| `JARVIS_CONTRACT_TIMEOUT` | no | Per-request timeout as a Go duration. The default is `15s`. |
| `JARVIS_CONTRACT_CC_ADMIN_KEY` | for CC node tests | command-center's `ADMIN_API_KEY`. Creates the CC node fixture. Without it every `cc_*` test skips. |
| `JARVIS_CONTRACT_MQTT_PORT` | for the MQTT test | The target's broker port (MBP: `1884`). Without it `TestCCMQTTCatalogue` skips. |
| `JARVIS_CONTRACT_MQTT_USERNAME` / `JARVIS_CONTRACT_MQTT_PASSWORD` | if the broker has auth | The shared broker credential (CC's `MQTT_USERNAME`/`MQTT_PASSWORD`). Empty means anonymous. |
| `JARVIS_CONTRACT_SLOW_TIMEOUT` | no | Timeout for inference calls (LLM, STT, TTS synthesis). The default is `180s`. |
| `JARVIS_CONTRACT_CALLBACK_HOST` | for the OCR callback test | An address the target can reach this test process at (jarvisd only; `127.0.0.1` for a local jarvisd). Without it `TestOCRFlowJobs/callback` skips. |
| `JARVIS_CONTRACT_RELAY_PORT` | for the fake relay test | Local port the fake push relay listens on (`127.0.0.1`). The target must reach it: on the MBP through `ssh -f -N -o ExitOnForwardFailure=yes -R 7735:127.0.0.1:<port> <user>@<mbp-host>` (legacy `RELAY_URL` is `host.docker.internal:7735`; Docker Desktop reaches the Mac's loopback); on jarvisd the `relay.url` notifications setting. Open the tunnel only around `TestNotificationsRelay`. Without it `TestNotificationsRelay` skips. |
| `JARVIS_CONTRACT_RECIPES_SLOW` | for the slow recipes tier | `1` runs LLM meal-plan generation, the grocery SKU-match job and photo import against the target's real model (`TestRecipesMealPlanGenerate`, `TestRecipesGroceryMatchJob`, `TestRecipesFromImageJob`). Uses `JARVIS_CONTRACT_SLOW_TIMEOUT` for polling. |
| `JARVIS_CONTRACT_RECIPES_PHOTO` | for the photo-import test | Path to a JPEG of a printed recipe (e.g. one of jarvis-recipes-server's `recipe_parsing_tests/image_based/*/1.jpeg`). |
| `JARVIS_CONTRACT_RECIPES_ADMIN_SECRET` | legacy, once | recipes' `ADMIN_SECRET`. `TestRecipesStock` seeds the stock reference data through `/admin/static-data/seed` when it is empty (reference data, never cleaned up). The MBP container sets none, so it is the code default `admin-secret`. |
| `JARVIS_CONTRACT_NOTIFICATIONS_ADMIN_KEY` | for the notifications admin test | jarvis-notifications' `ADMIN_API_KEY` (MBP: `docker exec jarvis-notifications-jarvis-notifications-1 printenv ADMIN_API_KEY`). Without it `TestNotificationsAdmin` skips. |
| `JARVIS_CONTRACT_WHISPER_SSH_CLEANUP` | no | `user@host:<whisper repo path>` (legacy only). Lets `TestWhisperVoiceProfiles` remove the empty `voice_profiles/<household>/` directory the legacy purge leaves behind. |

To get the admin token from the MBP without echoing it:

```sh
ssh <user>@<mbp-host> 'PATH=/opt/homebrew/bin:$PATH docker exec jarvis-auth-api printenv JARVIS_AUTH_ADMIN_TOKEN'
```

The CC admin key and the broker credential come from the CC container the same way
(`docker exec jarvis-command-center-jarvis-voice-api-1 printenv ADMIN_API_KEY MQTT_USERNAME MQTT_PASSWORD`).

Default ports are the legacy ones (PLAN §3.1): 7700 config, 7701 auth, 7702 logs,
7703 command-center, 7704 llm, 7706 whisper, 7707 tts, 7712 notifications, 7030 recipes,
7031 ocr and 7710 admin (jarvisd only; not in `TestHealth`'s loop).

## Harness

| File | What |
|---|---|
| `target.go` | Loads the env into a `Target`, which builds URLs per listener. `Do`/`Get`/`Post` send JSON. `T(t)` skips when no target is set; `NeedAdmin`/`Need` skip on missing credentials or on skipped listeners. A 429 with `Retry-After` ≤ 65 s is waited out and retried once or twice, because auth's per-IP flood guard is not under test. |
| `resp.go` | `Resp` with `ExpectStatus`, `ExpectShape`, `ExpectError(status, detail)` and so on. Every failure prints the request line, the status and the body. |
| `shape.go` | Shape matchers. `Obj` is an exact key set, as in pydantic models; `Open` is a subset. Also `Optional`, `String`, `Int`, `Bool`, `Eq`, `OneOf`, `NullOr`, `ArrayOf`, `MapOf`, `UUID`, `TimestampUTC`, `TimestampNaive`, and `ValidationError(loc…)` for FastAPI 422s. |
| `fixtures.go` | Throwaway fixtures created through the real APIs, tagged `contract-<runid>`. |
| `cc_helpers.go` | The command-center node fixture (`NewCCNode`, `SharedCCNode`) and `CCAdminH`. |
| `cc_mqtt.go` | A minimal raw-bytes MQTT 3.1.1 client: the **fake node**. `DialMQTT` (clean session, broker credential from the env), `Subscribe` at QoS 1, `Next`/`NextTopic` to take a received PUBLISH, `Publish` (QoS 1) for response topics, `ExpectMQTT` to assert QoS 1, retain=false and the payload shape. |
| `media_helpers.go` | For the LLM/STT/TTS contracts: `SlowDo`/`SlowJSON` (raw bodies, slow timeout, keeps `Transfer-Encoding`), `ExpectChunked`, `ExpectMediaType`, `ExpectHeaderVal`; `MultipartBody`/`FormFile`/`FormField`; `SineWAV` and `ParseWAV`; strict SSE parsing (`ParseSSE` for a whole body, `OpenSSE`/`Next` for incremental reads). |

### Fixtures

| Fixture | Created by | Cleaned up by |
|---|---|---|
| App client | `POST /admin/app-clients` (admin token) | `POST /admin/app-clients/{id}/revoke`. Auth has no delete, so revoked `contract-*` rows accumulate on the target. |
| User + household | `POST /auth/register`, which creates the user's solo "My Home" household. A jarvisd target with a superuser closes that to sign-ups without an invite: turn `auth.open_registration` on first (a superuser's `PUT /settings/auth.open_registration {"value": true}` on auth, or `AUTH_OPEN_REGISTRATION=true` in jarvisd's environment while no value is stored) | `DELETE /auth/me`, which deletes the user, cascades the solo household and its nodes, and fans out a purge to CC and notifications. |
| Superuser | the above, plus `PUT /admin/users/{id}/superuser` and a fresh login | demote, then delete |
| Node | `POST /admin/nodes` in a user's household, with service grants | `DELETE /admin/nodes/{id}` (deactivate). A 404 after the household cascade is fine. |
| CC node | CC `POST /api/v0/admin/nodes` with `X-API-Key: <ADMIN_API_KEY>`. CC registers the node in auth itself (services `["jarvis-logs"]`, CC auto-granted) and inserts its own row, so it cannot adopt an existing auth node (auth 400s a duplicate id). | CC `DELETE /api/v0/admin/nodes/{id}` with the owner's JWT. That publishes factory-reset, deactivates in auth, and hard-deletes the row, its settings requests and snapshots, and (FK cascade) its callback jobs. Auth's admin deactivate follows as a backstop. |

The `Shared*` fixtures are created once per run, and `TestMain` tears them down. Tests that
mutate a fixture use `New*`, which cleans up with `t.Cleanup`.

Other data the CC tests create and how it goes away: inbox cards are read back and deleted
through notifications' `DELETE /api/v0/inbox/{id}` (user JWT); routines are deleted; signals are
posted with `ttl_seconds: 60` and removed by CC's 30-minute signal sweeper (there is no delete
route); ambient-noise results and verify entries are in-memory with a TTL; the K2 and
device-control `/tmp` files are consumed by the waiting request.

If a run dies before its cleanup, the leftovers are `contract-*` users, nodes and app clients.
A stuck user can be removed with a superuser's `POST /superuser/users/{id}/temp-password`,
then a login as that user and `DELETE /auth/me`.

## Covered so far (green against the MBP Python stack, 2026-10-06)

| Area | Test | Frozen |
|---|---|---|
| Health | `TestHealth/*`, `TestLogsPing` | `GET /health` on all 10 listeners: status, body shape, and the identity literals (`service`, `status` values). Logs `GET /ping`. |
| Discovery | `TestConfigInfo` | `GET /info` == `{"service":"jarvis-config-service"}` (mobile LAN probe) |
| | `TestConfigServices` | `GET /services` (ServiceResponse key set; jarvisd adds an optional `pantries` array of `{id, url, name}`, decision 2026-11-11-several-pantries). The core names are present. `style=external&remote_host=H` rewrites to H, and the advertised auth and CC URLs actually answer `/health`. `style=dockerized` uses `host.docker.internal`. An unknown style is 422, which mobile's fallback relies on. |
| | `TestConfigServiceByName` | `GET /services/{name}` shape, and the 404 detail `Service '<name>' not found` |
| App-to-app | `TestAuthAppPing` | 200 `{app_id,name}`. 401 `Missing app credentials` / `Invalid app credentials` for wrong key, unknown app or revoked app. |
| Node validation | `TestAuthValidateNode` | 200 valid with `household_member_ids`. 200 `valid:false` with the exact reasons: `Invalid node credentials`, `Node not found`, `Node is inactive`, and `Node is not authorized to access service '<id>'`. 401 without app credentials; 422 on missing fields. |
| RS256 | `TestAuthPublicKey` | `{public_key (PEM), algorithm:"RS256", kid}`, and the PEM parses as RSA |
| User tokens | `TestAuthRegisterLoginRefresh` | RegisterResponse and TokenResponse key sets. The username defaults to the email's local part. Error details for duplicate email, bad password and unknown email (same detail, no account probing). Refresh rotates. Replaying within the grace window returns the same successor. `Invalid refresh token`. |
| | `checkAccessToken` | JWT header `alg` ∈ {HS256, RS256}; RS256 tokens verify against `/auth/public-key`. Claim key set `{sub, email, is_superuser, household_id?, jti, exp, iat}`. |
| | `TestAuthMe` | UserOut. 401 `Not authenticated` + `WWW-Authenticate: Bearer`. 401 `Could not validate credentials`. |
| | `TestAuthSetupStatus`, `TestAuthAdminToken` | `{needs_setup: bool}`; admin 401 `Unauthorized`; the app-client list shape |
| Log ingest | `TestLogsBatchApp` | `POST /api/v0/logs/batch` and `/api/v0/logs` with app credentials: 204 with an empty body, including for an empty batch. 422 on a bad level. 401 details. |
| | `TestLogsBatchNode` | `POST /api/v0/node/logs/batch` with `X-Node-Id`/`X-Node-Key`: 204. 401 `Missing node credentials`. 403 with validate-node's reason, including when the node lacks the `jarvis-logs` grant. |
| Settings | `TestSettingsAppAuth/*` | `/settings/`, `/settings/categories` and `/settings/{key}` on auth, logs, CC, llm, whisper, tts and recipes, with app credentials. Covers the SettingResponse key set, `total`, secret masking, the nested 404 `{"detail":{"error":{type,message,code}}}`, the 401 details, and 403 `Superuser access required` for a plain user. |
| | `TestSettingsConfigService` | config-service `/settings` is **superuser-only**: app credentials get 401 `Missing or invalid Authorization header`; a garbage token gets 401 `Invalid or expired token`. |
| | `TestSettingsSuperuserRead`, `TestSettingsOptionsOnSingleRead` | Superuser JWT reads; the single-read `options` bug (below) |
| LLM | `TestLLMChatCompletion` | Non-stream `POST /v1/chat/completions` key set: `id` (`chatcmpl-` + 8 hex), `object:"chat.completion"`, `created`, `model` (echoes `live`/`background`; anything else is forced to `live`), one choice `{index:0, message:{role:"assistant", content, tool_calls:null, tool_call_id:null}, finish_reason}`, `usage{prompt,completion,total}_tokens`, and the Jarvis `date_keys`: `null` unless `include_date_context:true`, then an array (`[]` when no date is mentioned). 422 for missing `messages`/`model`. |
| | `TestLLMChatStream` | `stream:true`: 200 `text/event-stream`, chunked, `Cache-Control: no-cache`, `X-Accel-Buffering: no`, `X-Request-Id` echoed (or a generated 32-hex id). Every event is exactly `data: <json>\n\n`. Frames are `{"delta": "<tok>"}`, then a final `{"done":true, "content", "usage", "tool_calls":null, "finish_reason"}` whose `content` equals the concatenated deltas. **No `[DONE]` sentinel, not OpenAI chunks, no `date_keys`.** Cancel: `POST /v1/chat/completions/cancel/{id}` → `{"status":"cancelling","request_id"}`, the stream ends with `{"cancelled": true}` and no done frame; an unknown id is 404 `{"detail":{"error":{type:"not_found", message:"No active stream with request id '<id>'", code:"request_not_found"}}}`. |
| | `TestLLMImageToTextModel` | An image to a text-only model (non-stream: the OpenAI error shape, see LEGACY-BUGs; stream: not refused) |
| | `TestLLMModels`, `TestLLMEngine`, `TestLLMDateKeyVocabulary` | Unauthenticated `GET /v1/models` (`{object:"list", data:[{id, object:"model", created:0, owned_by:"jarvis", supports_images?, context_length?}]}`), `GET /v1/engine` (`{inference_engine, backend_type, allows_caching, description}`, CC reads `allows_caching`), `GET /v1/adapters/date-keys` (`static_keys` etc., CC loads the vocabulary from it). |
| | `TestLLMEmbeddings` | `POST /v1/embeddings`: string or list input, `{object:"list", data:[{object:"embedding", embedding, index}], model, usage{prompt_tokens,total_tokens}}`, indices in input order, `[]` input → empty data and zero usage. |
| | `TestLLMQueueEnqueue` | `POST /internal/queue/enqueue` (CC's background-job payload): `{accepted:true, job_id, deduped:false}`, then `deduped:true` for the same `job_id`+`idempotency_key`. 400 nested errors with codes `expired` (`Job already expired`), `invalid_request`, `missing_schema`; 422 without `callback`. |
| | `TestLLMAppAuth` | 401 `Missing app credentials` / `Invalid app credentials` on chat, cancel, embeddings and enqueue (the proxy's own `auth/app_auth.py`). |
| | `TestLLMChatPriority` | **jarvisd-only** (legacy has no priority): `priority:"background"` → 200 chat completion; `priority:"urgent"` → 422 on `body.priority`. Skips unless `JARVIS_CONTRACT_IMPL=jarvisd`. |
| TTS | `TestTTSAudioFormat` | `GET /audio/format` `{sample_rate, channels:1, sample_width:2, provider}` |
| | `TestTTSSpeakStream` | `POST /speak/stream`: 200 `audio/raw`, chunked, decimal `X-Audio-Sample-Rate`/`X-Audio-Channels`/`X-Audio-Sample-Width` that agree with `/audio/format`, `X-Audio-Provider`; no `X-Assistant-Message` (that is CC's); headerless body of whole `channels × width` frames. |
| | `TestTTSSpeak`, `TestTTSEmptyText`, `TestTTSAppAuth` | `POST /speak`: 200 `audio/wav`, a complete RIFF WAV whose fmt chunk matches `/audio/format` and whose data is whole frames. Empty text (bug, below). The `require_app_auth` 401s on all three routes. |
| STT | `TestWhisperTranscribe` | `POST /transcribe` multipart: `file` (required, 422 `[body, file]` without it), optional `speaker_audio`; CC's extra form fields (`conversation_id`, `language`, `task`) are accepted and ignored. Response `{text, segments:[{t0_ms,t1_ms,text}], speaker:{user_id, confidence}, affect}`; `affect` is present and `null` (D38); `speaker` is always present, `{user_id:null, confidence:0}` with `?speaker_recognition=false`. 401s. |
| | `TestWhisperVoiceProfiles` | For a throwaway user: `GET /voice-profiles/check` `{exists, user_id, sample_count}`; `POST /voice-profiles/enroll?user_id&household_id[&sample_index]` `{status:"enrolled", user_id, household_id, sample_index, total_samples}` with auto-allocated indices, 400 `sample_index must be in [0, 999]`; `GET /voice-profiles/{uid}/samples`; `GET /voice-profiles?household_id` (hashed filenames); `POST /voice-profiles/verify` `{matched, confidence, user_id}`, 404 `No voice profile enrolled for user <id>`; `DELETE …/samples/{i}` `{status, user_id, sample_index, remaining_samples}`, 404 `Sample <i> not found for user <id>`; `DELETE /voice-profiles/{uid}` `{status, user_id, household_id}`, 404 `Voice profile not found`; `DELETE /voice-profiles/user/{uid}` `{status, user_id, households}` (idempotent). 422 on missing query params. |

| CC node auth | `TestCCNodeAuth` | Node `X-API-Key` on CC: missing header → 400 CC validation body (`header -> x-api-key`); bare key → 401 `Invalid API Key`; wrong key `Invalid node credentials`; unknown `Node not found`; valid in auth but no CC row `Node not configured locally`; no CC grant `Node is not authorized to access service 'jarvis-command-center'`. CC user JWT: 401 `Missing or invalid Authorization header` + `WWW-Authenticate: Bearer`, `Invalid token`. Admin key: 401 `Invalid Admin API Key`. |
| CC nodes | `TestCCNodeCreateAndHeartbeat` | Admin create answers **200** (not 201); duplicate → 400 `Node already exists locally`. `GET /admin/nodes/{id}` NodeResponse key set (incl. `adapter_hash`). Heartbeat `{"status":"ok"}` with an empty or full body; fields reflected in NodeResponse. jarvisd-only: `POST /nodes/{id}/problem-report` (N8, a member tells the household's admins) answers `{sent_to: [names]}`, then 429 for the same node and member within the hour. |
| | `TestCCNodeMQTTCredentials`, `TestCCNodeSettingsRequestsList` | `{username, password}` (string or null). Node's pending settings-request list; another node's path → 403 `Cannot access other node's requests`. |
| | `TestCCDateContext` | `/generate/date-context` against node-setup's strict `DateContext` model, plus the extra `relative_dates.last_night` and `time_expressions`. With a timezone: `user_timezone` string, `is_dst` bool. |
| Plugin API | `TestCCNodePlugin` | `/node/inbox-item` `{id, sent, withheld_by}`; household from the node; `metadata.node_id` injected with `setdefault` (caller wins); blank title → 200 `sent:false`. `/node/push-notification` `{sent, inbox_item_id, withheld_by}` and the delivered `confirmation` card (`metadata {command_name:"reminder", node_id, actions:[], draft:null}`). `/node/send-link`: non-http(s) → `sent:false`; the user-scoped `link` card with `metadata {url, type:"open_url"}`. The delivered cards are read back from notifications (`InboxItemResponse`). Validation and auth errors on all four. |
| | `TestCCNodeLLMChat` | `/node/llm/chat` → `{content: string}` (shape only, real model; skips if llm-proxy is unhealthy); a bad role → 400. |
| | `TestCCSignals` | `/signals` with node auth `{signal_id:int, mode:"open", proposed:false}`; household mismatch 403; no auth / bad node key 401 `Authentication required (X-Api-Key or X-Jarvis-App-Id/Key)`; app auth (LEGACY-BUG below). |
| CC media (2026-10-07) | `TestCCMediaTTS`, `TestCCMediaTranscribe` | M1 `/media/tts/speak` (complete WAV matching jarvis-tts `/audio/format`), M2 `/media/tts/speak/stream` (`audio/raw`, chunked, `X-Audio-*` = `/audio/format`, **no `X-Audio-Provider`**, whole frames), M3 `/media/whisper/transcribe` (whisper's body verbatim, with and without `speaker_audio`/`conversation_id`/`language`/`task`); CC's 400 validation body; node-auth 401s. |
| | `TestCCMobileAudio` | A1 `/mobile/stt` `{text, raw}` with `raw.speaker = {user_id: <jwt>, confidence: 1.0, source: "jwt"}`; A2 `/mobile/tts` WAV; 400 `body -> household_id: Field required`; 403 non-member; 401. |
| | `TestCCNodeVoiceEnrollment` | V7/V8 → MQTT verbs `enroll_voice`/`verify_voice` (`{request_id, user_id, household_id, prompt_text, duration_secs}`, defaults 8.0/5.0) → M4 enroll / M5 verify through CC → V9 `{status:"ok"}` → V10 202 `{"detail":"pending"}`, then the result once; V1 status; V6 delete; V7/V8 404/403/400. |
| CC voice (2026-10-07) | `TestCCVoice` | Shape only, real model: `/conversation/start` `{status:"success", conversation_id, home_context}`; `/voice/command/stream` either 200 `audio/raw` + URL-quoted `X-Assistant-Message` or 202 VoiceCommandResponse (full key set; jarvisd adds `request_information.content_filter: "no_explicit"` only on a child speaker's turn, N10, so a node's music command asks for non-explicit tracks); blocking `/voice/command`; `/continue` and `/continue/stream` on the no-LLM path (every tool result carries a message); `/voice/acknowledge` keyword pools; `/wake-response` `{text}`; `/conversation/end`; preconditions (`/voice/command` 422 vs `/stream` 400 `Conversation not initialized for tool-based flow`, `/continue` 422 `Conversation <cid> not found or expired`, `/continue/stream` 202 `{"fallback":"use_blocking_continue"}`). Then admin `/admin/traces?node_id` (exact list keys) and `/admin/traces/{id}` (spans), 404 `Trace not found`. |
| CC node routes (2026-10-07) | `TestCCProvisioning` | `/provisioning/token` (admin key or JWT; `prov_` token, uuid `node_id`, `expires_in:600` (jarvisd 1800); jarvisd's optional `node_command_center_url`/`node_config_service_url`, present only when it can work out a node-facing URL; refresh keeps the id and voids the old token; 400 `Node already registered`; 401 `Authentication required` / `Invalid API key` / `Invalid or expired JWT`) and `/nodes/register` (201 NodeCreateResponse, room body > token > `default`, one-time token, 401 `Invalid or expired provisioning token`). |
| | `TestCCAdminNodesPatchAndList`, `TestCCReleasesLatest` | PATCH `/admin/nodes/{id}` (admin key, partial update, 404, 401); `GET /admin/nodes` (`household_id`, `include_inactive`, membership scoping, 403); `/releases/latest` `null` or `{tag, version, published_at}`. |
| | `TestCCNodeUpdateTasks` | `/nodes/{id}/update` with an explicit version (no GitHub egress), 409 `{"detail":{message, task_id, state}}`; heartbeat `pending_update {task_id, target_version}` once; `/tasks/{tid}`; `/nodes/tasks/{tid}/status` (node, `failed` only, 409 `Task is already failed`, 404 for another node); cancel (`Cancelled by user`, 409); history newest first, `limit` clamped. |
| Fake relay (2026-10-07) | `TestNotificationsRelay` | notifications → relay: `POST /v1/send` with `Authorization: Bearer <jwt>`, `X-Household-Id`, `{tokens, title, body, data, priority}` (`data` `{}`, `priority` `"default"`); `/v1/register {household_id}` → `{jwt}` when no JWT is pinned (jarvisd); `DeviceNotRegistered` deactivates the token. |
| Device binding (jarvisd-only, 2026-11-10) | `TestCCDeviceNodeBinding` | Optional import `node_id`, exact registry shape with nullable binding, immutable binding, unchanged legacy import, connection-mismatch 409 and invalid pairing session 409. Browser fixture also exercises scan → import → state → PIN pairing over real HTTP/MQTT. |
| MQTT rows (2026-10-07) | `TestCCMQTTRows` | Rows 5 config/push (+ pending/ack), 7 device-scan, 8 device-list, 9 device-state (`/device-state-results`), 11 bluetooth-scan, 12 bluetooth-pair, 16–18 package-install/uninstall/revert (verify, `restarting`, 409s), 22 `jarvis/auth/{provider}/ready` (OAuth session, PKCE authorize URL, exchange, one-time credential pull); verbs `invalidate_device_cache`, `device_removed`, `toggle_command`, `report_tools` (`/mobile/node-tool-reports`), `tool_call` (via the `appt.upcoming` leave-by reaction, the only LLM-free trigger). Plus the provisioning-auth errors shared by those routes. |
| MQTT | `TestCCMQTTCatalogue` | See the MQTT row in the checklist below. Each publish: exact topic, QoS 1, retain=false, payload key set. Plus the round trips around them: settings request → node GET/PUT snapshot → 409 on a second PUT → mobile 202-with-body pending and 200 fulfilled; K2 nudge → node pull (one-time; 403 `Node mismatch`) → ack → 200 `{ok, node_id, kid}`, and a failed ack → 502 with the node's error; callbacks create → node GET payload (404 for another node) → result → mobile status; `/commands/{rid}/verify` (mismatch false and not consumed, owner true, replay false); ambient-noise trigger/clamp/result/poll; `/nodes/{id}/actions` and routine run-now via `/device-control-results`; command-data request/response over MQTT; DELETE → factory-reset → `verify-reset` 200 then 404 `Invalid or expired reset token`. |

Not frozen on purpose:

- Loki rejecting old timestamps with 502 (`Failed to push logs to Loki`). That is Loki's behaviour, not a contract.
- The current `auth.algorithm`. Tokens may be HS256 or RS256.
- `needs_setup`'s value.
- The LLM health `model_service` blob.
- Any LLM content, transcript text, audio samples, or the TTS sample rate itself (16000 Piper on the MBP, 24000 Kokoro in prod); only that the headers, `/audio/format` and the WAV agree.
- The queue **callback envelope** `{job_id, job_type, finished_at, status, result, error, timing, metadata}` (llm-proxy `queues/tasks.py`). Freezing it needs a listener the target can POST to; the enqueue test points the callback at a closed port on the target's loopback.
- The stream **error frame** `{"error": "Model service error <status>"}` / `{"error": "Model service connection error: …"}`. The model service only refuses a stream for an unloaded slot, a non-streaming backend or a bad internal token, none of which a black-box test can cause. It is documented here so the Go port keeps it.

## LEGACY-BUGs frozen as-is

These are marked `// LEGACY-BUG:` in the tests. Per D8, Go fixes bugs by default, so each one
becomes an intended divergence: when the Go module lands, flip the assertion and log it.

1. **Single-key settings read drops `options`.** `GET /settings/{key}` never passes `options`,
   so it is always `null` even when the list shows options (jarvis-settings-client `routes.py`
   `get_setting`). Test: `TestSettingsOptionsOnSingleRead`.
2. **Logs answers bad node credentials with 403, not 401.** The detail is validate-node's
   reason. Every other service uses 401. Test: `TestLogsBatchNode/invalid_credentials`.
3. **Naive timestamps** with no zone, in config-service `created_at`/`updated_at` and in the logs
   and CC `/health` `timestamp`. jarvis-auth emits zoned (`…Z`) timestamps. Tests:
   `serviceShape`, `healthShapes`.
4. **Logs `/health` reports `degraded` with HTTP 200** when Loki is down, so the registry probe
   shows it as healthy. Test: `healthShapes[Logs]`.

LLM, STT and TTS (`llm_test.go`, `tts_test.go`):

- **TTS empty text is 200 JSON `{"error":"No text provided"}`** on `/speak` and `/speak/stream`, which CC relabels as audio (docs/cc/06 §8 item 7). Test: `TestTTSEmptyText`.
- **Stream final frame `usage` is `{}`** with the in-process GGUF backend (the REST backend sends counts). Test: `streamFinal`.
- **Non-stream image to a text-only model is 500 `internal_server_error`** wrapping the model service's 400 in the message. llm-proxy #86 (2026-10-03) fixed this to a 400 `invalid_request_error`, but the MBP's running proxy predates it; the test accepts either. Test: `TestLLMImageToTextModel/non-stream`.
- **The stream path never checks for images**: the same request streams a normal answer. Test: `TestLLMImageToTextModel/stream`. jarvisd refuses it with the non-stream 400 before the stream opens (D8, docs/llm/02 §3.9); the test branches on `Jarvisd()`.

Also seen, not frozen: on the stream path `reasoning_budget: 0` did not stop Qwen3 thinking on the MBP (deltas start with `<think>`). The queue worker's expiry branch calls `_send_callback` without the required `job_type`/`metadata` arguments (a `TypeError` instead of an `expired` callback). Whisper's account purge removes the user directory but leaves the empty `voice_profiles/<household_id>/` directory behind, so **each run of `TestWhisperVoiceProfiles` leaves one empty directory on the target** (no API removes it).

5. **`/signals` app-to-app auth is always 502** `Auth service unavailable` on the MBP: it reads
   jarvis-auth's URL from env `JARVIS_AUTH_URL` only (default `localhost:7701`, which inside the
   CC container is nothing), never discovery or `JARVIS_AUTH_BASE_URL`. Test:
   `TestCCSignals/app_auth`.
6. **`/generate/date-context` without a timezone** returns `user_timezone: null` and
   `is_dst: null`, which node-setup's strict model rejects; an unknown zone is a 500 with a
   non-FastAPI `{"error": …}` body. D40 Q11. Test: `TestCCDateContext`.
7. **`trusted: true` in published `action` and `routine` commands** (doc 05 §8.1, D4/D7). Test:
   `TestCCMQTTCatalogue/action`, `/routine_sync_and_run_now`.
8. **`/device-control-results/{rid}` is unauthenticated** (doc 05 §8.2, D4). Same tests.
9. **No household check** on the settings `/result` poll and on the ambient-noise trigger
   (doc 05 §8.4, D4/D5): a user from another household gets 202 / 200. Tests:
   `TestCCMQTTCatalogue/settings_request`, `/ambient_noise_and_verify`.
10. **Naive timestamps** on CC too (`last_seen`, settings requests, snapshots, callbacks), same
    as 3.

11. **0.6 leftovers (2026-10-07):** empty TTS text on M1/M2 is 200 with the JSON error body
    labelled `audio/wav` / `audio/raw` (D8: 400); M5 with no profile and a second V6 delete are
    unhandled 500s (D8: 404; uvicorn then drops the keep-alive connection, so the test closes
    idle connections); M4 enrolls any user with no pending V7 start and V10 has no ownership
    check (D4: 403); `/provisioning/token` has no household check (D4/D5: 403); `config/pending`
    and `config/{id}/ack` are unauthenticated (D6); `/device-state-results` and
    `/mobile/node-tool-reports` are unauthenticated (D4); `trusted:true` on `report_tools` and
    `tool_call`; naive timestamps on provisioning tokens, node tasks and traces. Not frozen:
    `POST /nodes/{id}/config/push` never checks household membership.

Seen while reading but not observable black-box: logs' node routes enrich entries with
`context.user_id` from validate-node's `user_id`, a field validate-node never returns, so it is
always `null` in Loki.

## jarvis-auth: every route (green twice in a row against the MBP, 2026-10-06)

All **62** routes jarvis-auth serves are covered (MBP checkout: git `main` plus the uncommitted
RS256 WIP that adds `/auth/public-key`). Files: `auth_test.go`, `auth_account_test.go`,
`auth_households_test.go`, `auth_invites_test.go`, `auth_admin_test.go`,
`auth_internal_test.go` and `auth_superuser_test.go`, with helpers and shapes in
`auth_fixtures.go`. `scripts/contract.sh -run TestAuth` takes about 4 minutes, mostly waiting
out the 30/min/IP limiter on register/login/refresh.

Extra fixtures in `auth_fixtures.go`, all cleaned up LIFO, so a household or node goes before
its owner: `RegisterUser` (register with an invite code or `X-Household-Id`), `DisposableUser`
(for a test that deletes the user itself), `NewHousehold` (cleanup deletes it as the owner),
`AddMember`, and `NewHouseholdNode` (registered *by* a user; it is deactivated first, since an
active node blocks `DELETE /auth/me`). After both runs, the auth DB had no `contract-*` users,
nodes, active app clients, memberless households, or orphaned user-scoped settings.

| Route | Test |
|---|---|
| `GET /health` | `TestHealth/auth` |
| `POST /auth/register` | `TestAuthRegisterLoginRefresh`, `TestAuthRegisterHousehold` (`X-Household-Id`, unknown household, bad invite, bad email), `TestAuthInvites/register_with_code` |
| `POST /auth/login` | `TestAuthRegisterLoginRefresh`, `TestAuthLoginLockout` (429 `Too many failed login attempts. Please try again later.` after 8 failures, `Retry-After: 900`), temp-password login in `TestAuthSuperuserTempPassword` |
| `POST /auth/refresh` | `TestAuthRegisterLoginRefresh`; revocation in `TestAuthLogout`, `TestAuthChangePassword`, `TestAuthDeleteMe`, `TestAuthSuperuserTempPassword` |
| `POST /auth/logout` | `TestAuthLogout`: 204 always, even for unknown tokens; one family vs. `all_devices` |
| `POST /auth/change-password` | `TestAuthChangePassword`: `Incorrect password`, `New password must be different from the current password`, 422, revokes all refresh tokens; clears `must_change_password` in `TestAuthSuperuserTempPassword` |
| `GET /auth/me` | `TestAuthMe` |
| `DELETE /auth/me` | `TestAuthDeleteMe`: 401 `Incorrect password`, 409 `Cannot delete account with nodes registered to it`, 409 sole-admin-of-shared-household, then 204, after which token, refresh and login fail, the solo household's nodes are gone and the shared household survives |
| `GET /auth/public-key` | `TestAuthPublicKey` |
| `GET /auth/setup-status` | `TestAuthSetupStatus` |
| `POST /auth/setup` | `TestAuthSetup`: 409 `Setup already completed` only (see below), also with a wrong `X-Jarvis-Setup-Token` (jarvisd AD2: the token only matters before the first superuser) |
| `POST /auth/switch-household` | `TestAuthSwitchHousehold`: `{access_token, household_id}`, new jti, the `household_id` claim is the target; 403 `Not a member of this household` for another or nonexistent household |
| `POST /auth/signin-codes`, `POST /auth/signin-codes/redeem` | `TestAuthSignInCodes` (**jarvisd-only**, N2 QR sign-in): 201 `{code, expires_at, url, qr_svg}`; redeem answers the login response once, then 401 `Invalid or expired sign-in code`; 422 without `code` |
| `POST/GET /households`, `GET/PATCH/DELETE /households/{id}` | `TestAuthHouseholdsCRUD` |
| `GET/POST /households/{id}/members`, `PATCH/DELETE …/members/{uid}`, `POST …/leave` | `TestAuthHouseholdMembers` |
| `GET/POST /households/{id}/nodes` | `TestAuthHouseholdNodes` (also used by `TestAuthDeleteMe`) |
| `POST/GET /households/{id}/invites`, `DELETE …/invites/{id}`, `GET /invites/{code}/validate`, `POST /households/join` | `TestAuthInvites` |
| `POST/GET /admin/app-clients`, `POST …/{id}/rotate`, `POST …/{id}/revoke` | `TestAuthAdminAppClients`, `TestAuthAdminToken`, `TestAuthAppPing/revoked` |
| `POST/GET /admin/nodes`, `GET/DELETE /admin/nodes/{id}`, `POST …/rotate-key`, `POST …/services`, `DELETE …/services/{sid}` | `TestAuthAdminNodes` (rotate-key: the old key gets `Invalid node credentials` at validate-node) |
| `PUT /admin/users/{id}/superuser`, `GET /admin/users/{id}`, `GET /admin/users/by-email/{email}` | `TestAuthAdminUsers` (messages are Python f-strings: `already has is_superuser=True`) |
| *every* `/admin/*` route | `TestAuthAdminTokenRequired`: 401 `Unauthorized` with no token, a wrong token, app credentials, or a superuser JWT |
| `GET /internal/app-ping`, `POST /internal/validate-node` | `TestAuthAppPing`, `TestAuthValidateNode` |
| `POST /internal/nodes/register`, `POST/DELETE /internal/nodes/{id}/services[/{sid}]`, `DELETE /internal/nodes/{id}`, `POST /internal/validate-node-household` | `TestAuthInternalNodes` (the calling app is auto-granted) |
| `POST /internal/validate-household-access` | `TestAuthInternalHouseholdAccess` (`User has member role, requires power_user or higher`; checked against the requested household, per D5) |
| `GET /internal/users/batch` | `TestAuthInternalUsersBatch` (`{"users":{"<id>": username}}`, plus jarvisd's optional `display_names` `{"<id>": name or null}`, 400 `Maximum 100 user IDs per request`, 422 `[query, user_ids]`) |
| every `/internal/*` route | `TestAuthInternalAppAuth`: 401 `Missing app credentials` (a user JWT counts as missing), `Invalid app credentials` |
| `GET /superuser/households`, `/superuser/users`, `/superuser/nodes` | `TestAuthSuperuserViews`, `TestAuthSuperuserAuth` |
| `POST /superuser/users/{id}/temp-password` | `TestAuthSuperuserTempPassword`: server-generated or chosen, revokes sessions, login carries `must_change_password: true`; 422 bounds, 404 `User not found` |
| `GET /settings/`, `/settings/categories`, `/settings/{key}` | `TestSettingsAppAuth/auth`, `TestSettingsSuperuserRead/auth` |
| `PUT /settings/{key}`, `POST /settings/invalidate-cache`, `POST /settings/sync-from-env` | `TestAuthSettingsWrite`, plus `TestAuthSuperuserAuth` (writes take a superuser JWT only, so app credentials get 401 `Not authenticated`) |

Auth error conventions, frozen across these tests:

- **User-JWT routes:** no token or a non-Bearer header gives 401 `Not authenticated` with
  `WWW-Authenticate: Bearer`. A bad token gives 401 `Could not validate credentials`.
- **Superuser routes:** a non-superuser gets 403 `Superuser access required`. This is decided
  from the DB, not the token's `is_superuser` claim, so a demoted user's old token is refused
  and a freshly promoted user's old token is accepted.
- **Household routes:** a non-member gets 403 `Not a member of this household`, and so does a
  request for a household that doesn't exist. An insufficient role gets 403
  `Requires <role> role or higher`.

Not testable black-box, and why:

- `POST /auth/setup` happy path, and jarvisd's setup-token 401/403 (AD2): they only run when the target has no superuser (unit-tested in `internal/modules/auth` `TestSetupToken*`).
- `POST /settings/sync-from-env` happy path: it rewrites system settings from the target's env.
- Expiry paths: `Refresh token expired` (14 days on legacy, 30 on jarvisd), `Temporary password expired…` (the minimum
  is 1 h), and invite expiry (the minimum is 1 day).
- Inactive users: no route deactivates one. That also covers temp-password's 409 for a
  deactivated user.
- Refresh-family revocation on reuse: on jarvisd it is the setting `auth.token.revoke_family_on_reuse`
  (env fallback `REFRESH_TOKEN_REVOKE_FAMILY_ON_REUSE`), off by default and on the target
  (unit-tested in `internal/modules/auth` `TestRefreshRevokeFamilyOnReuse*`, `TestRefreshGraceMissNeverRevokesFamily`).
- The DELETE /auth/me 502 when a downstream purge 5xxes.
- The admin token compare is not constant-time (`!=`). That is not observable over HTTP.

LEGACY-BUGs (marked `// LEGACY-BUG:` in the tests):

- **Security, high: `POST /auth/register` with `X-Household-Id: <uuid>` joins that household
  as a member with no invite**, unauthenticated. Test: `TestAuthRegisterHousehold`.
- Security, low: logout, change-password and temp-password revoke refresh tokens only. **Access
  tokens stay valid until they expire** (default 30 min). Tests: `TestAuthLogout`,
  `TestAuthChangePassword`, `TestAuthSuperuserTempPassword`.
- Security, low: **rotating a revoked app client re-activates it.** Test:
  `TestAuthAdminAppClients/revoke`.
- An admin can **kick a member out of their only household**, leaving them with none, though
  `/leave` refuses that. Test: `TestAuthInvites/register_with_code`.
- `POST /households/{id}/leave` for a non-member is **404**, where every other household route
  answers 403 with the same detail. Test: `TestAuthHouseholdMembers/leave`.

Seen while reading, not frozen: the login and refresh `household_id` claim is the user's
*first* membership (`.first()` without `ORDER BY`), so for a multi-household user it is
arbitrary. A token from `switch-household` keeps its `household_id` after the user leaves or is
kicked from that household. Auth never re-checks it; consumers that trust the claim must.

## jarvis-notifications: every route (green twice in a row against the MBP, 2026-10-06)

`contract/notifications_test.go`, **7 tests** (`-run TestNotifications`), covering all 18 routes:
`/info`, `/health`; mobile (user JWT) inbox list (filters, paging, 422s), unread count, get
(auto-marks read), `PATCH …/read`, delete, bulk read/delete, `POST`/`DELETE /tokens`,
`/tokens/me`, `DELETE /me/data`; services (app-to-app) `POST /inbox`, `PATCH /inbox/{id}`,
`/notify`, `/notify/batch`; admin (`X-Api-Key`) `/admin/stats`, `/admin/cleanup`.

- **Visibility** needs no second member: items are written with app credentials into the user's
  household for another user's id (invisible: 404 `Item not found`), household-wide
  (`user_id` null: visible), and into another household (404).
- **Auth details frozen:** no/non-Bearer credentials → 401 `Not authenticated` with
  `WWW-Authenticate: Bearer`; bad JWT → 401 `Invalid or expired token`; app → 401
  `Missing app credentials` / `Invalid app credentials`; admin header missing → 422
  (`["header","X-Api-Key"]`), wrong → 401 `Invalid admin key`. Auth runs before body validation.
- **Push is never delivered.** Tokens are obviously fake (`ExponentPushToken[contract-…]`).
  The legacy service forwards to a relay (`RELAY_URL`, which fronts Expo); on the MBP it points
  at `host.docker.internal:7735`, where nothing listens, so a send to a device is
  `delivery_status: "failed"`, `failure_count: 1` (`relay_unreachable`). jarvisd queues the push
  durably (D31) and answers `"pending"`; the test accepts either. A repeat within 60 s is
  deduped (`skipped`, `token_count: 0`).
- Quirks frozen: an empty `metadata` dict is stored as `null` on create (but `{}` on PATCH);
  `PATCH /inbox/{id}` is household-scoped only (it may edit another member's item); `DELETE
  /tokens` deactivates any token for any authenticated user, and an inactive token is still
  "found"; the batch path does not validate `priority`; a bad `target_type` mid-batch is 400
  after the earlier items were sent.
- **Leftovers:** tokens and personal items go with the fixture users (account deletion purges
  notifications); the tests delete the household-wide items they create. `notification_log`
  rows (7 per run) stay: they are the audit trail, with no delete API, pruned after 30 days.

## jarvis-ocr-service: every route (green twice in a row against the MBP, 2026-10-06)

`contract/ocr_test.go`, **9 tests** (`-run TestOCR`), covering every route: `GET /v1/providers`,
`GET /v1/queue/status`, `POST /v1/ocr` + `GET /v1/ocr/jobs/{id}`, `POST /v1/ocr/batch`, the
`/settings` router (reads, writes, auth), plus `/health` in `TestHealth`. `TestOCRFlowJobs`
covers jarvisd's new `POST /v1/ocr/jobs` and is **jarvisd-only** (Python has no such route; it
replaces the Redis queue-flow handoff with recipes, see `docs/schema/ocr.md`).

- **Engines.** The MBP has none available (no tesseract binary; Apple Vision, remote OCR and
  LLM vision off), so there the image tests take the "no engine" branch: auto batch → 500
  `Internal server error…`, a named unavailable provider → 400 `Provider 'tesseract' is not…`.
  The "engine" branch (a generated PNG reading `HELLO`, boxes from tesseract) was proven against
  the same Python code (the MBP checkout, run locally in the ocr-service image with tesseract
  and this box's jarvis-auth) — green twice — and against jarvisd with and without tesseract.
- **Auth details frozen:** missing either header, or a user JWT → 401
  `{"detail":{"error_code":"unauthorized","error_message":"Missing or invalid app credentials"}}`.
  Auth runs before body validation. `/settings` uses the shared settings-client guards (reads:
  superuser JWT or app; writes: superuser JWT only, `Missing or invalid Authorization header`).
- **422 locs** frozen for both bodies (missing image/base64/content_type, provider and mode
  literals, `json_invalid`, `images` min 1 / max 100). Bad base64 is a 400
  `Invalid base64 image data at index <i>: …` (Python's lenient decoder: only bad padding fails).
  A cut engine (`easyocr`) is 400 `Provider 'easyocr' is not enabled or available. Available providers: …`.
- `GET /v1/queue/status` keeps its Redis-shaped body; jarvisd reports its embedded queue
  (`redis_connected: true`, `queue_name: "jarvis.ocr.jobs"`).
- The settings write test PUTs `ocr.max_attempts` with its current value (no behaviour change)
  and never calls `sync-from-env` with a superuser (it would copy the target's env into its DB).
- **Leftovers:** Python's `POST /v1/ocr` writes `ocr_job:<uuid>` (24 h TTL) and a queue message
  the worker drops. No delete route; the TTL removes the key. jarvisd purges job records after
  24 h. The callback subtest needs `JARVIS_CONTRACT_CALLBACK_HOST` (an address the target can
  reach the test process at; `127.0.0.1` for a local jarvisd) and skips without it.

LEGACY-BUGs (marked `// LEGACY-BUG:`; jarvisd fixes them, the tests branch on `JARVIS_CONTRACT_IMPL`):

- **Bad app credentials answer 503 `auth_unavailable` the first time.** `verify_app_auth`
  raises its 401 inside a `try` whose `except Exception` turns it into 503; only the cached
  failure (10 s) is a 401. jarvisd: 401 every time.
- **`POST /v1/ocr` jobs never run.** The endpoint enqueues `{job_id, request}`, the worker
  validates the queue-flow v1 envelope and silently drops anything else, so the job stays
  `pending` until its TTL. jarvisd runs it (the tier chain) to `completed`/`failed`.
- Not frozen (shape-level only): the batch path's LLM validation tested a tuple's truthiness,
  so garbled output was never rejected there; jarvisd honours the verdict.

## jarvis-recipes-server: every kept route the app calls (green twice against the MBP, 2026-10-08)

R0 of [docs/recipes/00-inventory.md](../recipes/00-inventory.md) §14. Files: `recipes_test.go`
(synchronous routes), `recipes_jobs_test.go` (jobs), `recipes_helpers.go` (fixtures, shapes).
`scripts/contract.sh -run TestRecipes` takes about 17 s; the slow tier
(`JARVIS_CONTRACT_RECIPES_SLOW=1`) adds about 30 s on the MBP's Qwen3-8B. The target needs its RQ
worker (`jarvis-recipes-server-parse-worker-1` on the MBP) for the job tests.

**Fixture.** `SharedKitchen`: Owner and Member in Owner's household (Member's token from
`/auth/switch-household`, because a login token names the *first* membership) plus an Outsider. Every
recipe, plan, staple and mapping is deleted through the API; plan cleanups run before recipe cleanups.
**Leftovers the API cannot delete**, all tied to throwaway user ids: parse-job rows, stage recipes (from
LLM generation), the recipes `users` shadow rows (recipes has no account purge), global tags
(`contract-tag-*`, fixed names so they are reused), and `/media` uploads.

| Route (§3 #) | Test |
|---|---|
| #1–#5 recipes CRUD | `TestRecipesCRUD`, `TestRecipesQuantityEdgeCases`: RecipeRead key set; `quantity_value` a 4-decimal string re-parsed from `quantity_display` (`1/0` → null); prep/cook fold into total; PATCH null-keeps, lists replace; 404 `Recipe not found`; 422 `path.recipe_id` (also `GET /recipes/jobs`, #16, which jarvisd leaves unregistered) |
| #6, scoping | `TestRecipesScoping`: member reads and edits, outsider 404 everywhere, author-only `/recipes/user/{id}` |
| #7, #8 | `TestRecipesMealPlanJobRoutes` (stage 404 `Not found`, 422), `TestRecipesAuth` (core stub 404, no auth) |
| #11 preflight | `TestRecipesParseURLAsync`: blocked hosts 400 `{"detail":{error_code:"invalid_url", message, status_code:null, job_id}}`; public URL 200 `next_action:"webview_extract"`; the id 404s |
| #12, #13, #15, #2 + `parse_job_id` | `TestRecipesWebviewImport`: JSON-LD payload → COMPLETE, `result` key sets frozen (`recipe_draft`, `pipeline`), author-only, job list item, commit → COMMITTED → 409 `Parse job not ready`, 404 `Parse job not found` |
| #12 errors | `TestRecipesJobErrors`: empty payload → ERROR `invalid_payload`/`no content to parse`; `image_upload` → `not_implemented` |
| #17 | `TestRecipesCancel`: cancel at once → 200 CANCELED and it sticks; COMPLETE → CANCELED; COMMITTED/ERROR/CANCELED → 409 `Job cannot be canceled`; 404s |
| #19 | `TestRecipesFromImageValidation` (422 `body.images`, 400 too many/empty/unrecognized, 413); slow `TestRecipesFromImageJob` |
| #20, #22 | `TestRecipesMedia`: draft literal, relative `/media/<32 hex>.jpg` (RD3), unauthenticated GET with ETag/Last-Modified, 404 `Not Found` |
| #23, #24 | `TestRecipesTags` |
| #27, #28 | `TestRecipesStock`: 198 ingredients, 51 units, default limit 10, `q`, limit bounds |
| #31, #32 | `TestRecipesMealPlanJobRoutes` (422 locs, 404); slow `TestRecipesMealPlanGenerate` (MealPlanResult shape, stage read) |
| #33, #34 | `TestRecipesRandomPlan`: tag preference, no repeats, `incomplete`, reroll `date:null`/`meal_type:""`, 409 detail |
| #36–#41 | `TestRecipesPlanner`: commit 200, lax `recipe_id`, current `{}`, summaries span the items, swap on move, 409/404 details, stage 404, delete |
| #42 | `TestRecipesShoppingAndCart`: grouping by key then lowercased unit, sums, `unparsed`, sorted, staples flagged, out-of-range items excluded |
| #43–#45 | `TestRecipesStaples`: normalised name, idempotent 201 across members, 422 shapes, 404 |
| #46–#48 | `TestRecipesSkuMap`: upsert, `raw`, retailer literal, 404 |
| #49 | `TestRecipesShoppingAndCart` (staples excluded, `amount_display`, pack quantity, URL quoting, `match_job_id` null cases, plain-detail 422); slow `TestRecipesGroceryMatchJob` (job result, manual row never overwritten) |
| auth | `TestRecipesAuth`: 401 `Not authenticated` + `WWW-Authenticate: Bearer` (also Basic), 401 `Invalid or expired token` for garbage, `alg:none` and an HS256 token signed with `change-me` (PR #39); auth before body validation |
| 422 shape | `TestRecipesValidation`: `{error_code:"validation_error", message:"Invalid request payload.", details:[{field, message}], job_id}`, `field` = dotted loc, fresh `job_id` per response |

Already covered elsewhere: `/health` (`TestHealth/recipes`) and `/settings` (`TestSettingsAppAuth/recipes`).
CUT routes (#9, #10, #14, #16, #18, #21, #25, #26, #29, #30, #35) have no tests; #29 is used only to seed.

LEGACY-BUGs and decided changes (`Jarvisd()` branches):

- **B1 / RD5**: prep/cook always null on legacy; jarvisd returns them (`expectPrepCook`).
- **B9**: `POST /tags` never commits, so a repeat mints a new phantom id; jarvisd returns the same id.
- **B14**: `/planner/commit` accepts another household's recipe (its title leaks into the plan) and 500s on a
  missing id; jarvisd 404 `Recipe not found`.
- **Delete a recipe in a plan**: legacy 500 (NotNullViolation, nothing deleted, keep-alive dropped); jarvisd 204 and
  the plan loses the item.
- **B6**: the job list's `preview` is `{title:null, source_host:null}` on legacy; jarvisd fills it.
- **RD7**: legacy scopes to the token's household only; jarvisd reads the union of the caller's households (a
  member's solo-household token sees the kitchen and vice versa; outsiders still 404).
- **RD2**: jarvisd never selects a core/stage recipe in generation.

Not proven against legacy: **`TestRecipesFromImageJob`**. The MBP's recipes container has no `S3_BUCKET`, so
from-image answers 500 `Failed to upload images: …`; the test is for jarvisd (R8). Not testable black-box:
the 410 `Stage recipe expired` (72 h), staples delete-by-name (needs duplicate rows the API cannot create).

## Remaining wire contracts (PLAN §6 Phase 0 item 4)

- [x] **LLM stream frames.** Done against the MBP's Qwen3-8B (`llm_test.go`): framing, delta,
  final and cancelled frames, non-stream key set, `date_keys`, models/engine/date-key vocabulary,
  embeddings, enqueue + dedup, app-auth errors. There is no `[DONE]` terminator.
  - Still open: the queue callback envelope (needs a reachable listener) and the stream error
    frame (not triggerable black-box); see "Not frozen on purpose".
  - For CC's own streaming (the voice path and `/node/llm/chat`), CC needs a **fake LLM**: an
    OpenAI-compatible scripted server in `contract/fakes/llm`. Point CC at it via
    `jarvis-llm-proxy-api` in `/services`, or via a CC setting. That requires re-registering the
    service on the target, so do it only on a dev box and restore it afterwards.
- [x] **Voice PCM stream headers.** jarvis-tts side (`tts_test.go`); STT `/transcribe` and the
  voice-profile routes (`whisper_test.go`); CC's media proxy, which re-emits the headers, and
  the voice-stream routes (`cc_media_test.go`, `cc_voice_test.go`, 2026-10-07).
  Original scope: jarvis-tts `POST /speak/stream`, and CC's media proxy, which re-emits them. Covers `X-Audio-Sample-Rate`, `X-Audio-Channels`,
  `X-Audio-Sample-Width`, `X-Audio-Provider`, the content type, and chunked raw PCM whose
  length is a multiple of `channels × width`.
  - TTS needs node or app auth: a node fixture with the tts service grant. CC's proxy also needs
    a CC node row (see the note above).
  - The STT side: whisper `/transcribe` request and response shape with a short WAV fixture
    (`internal/audio` can generate a sine).
- [x] **MQTT topic catalogue**: every row but 21 (no LLM-free trigger), 10 (D29) and 19 (cut, D5; since ported, untested)
  since 2026-10-07; the rows below plus `TestCCMQTTRows` (see the coverage table). History:
  `TestCCMQTTCatalogue` with the fake node in
  `cc_mqtt.go`. Covered rows of docs/cc/05 §2.4: **1** `commands` (verbs `callback`,
  `update_node_config`, `preview_led_pattern`, `play_test_sound` (jarvisd-only, N5), `measure_ambient_noise`, `action`, `routine`),
  **2** `settings/request` (with and without `include_values`), **3** `k2/provision`, **4**
  `factory-reset` (the DELETE path, no `task_id`), **6** `routines/sync`, **13**
  `bluetooth-disconnect`, **14** `bluetooth-discoverable`, **20** `command-data/{op}` (op
  `commands`) with the node's `…/response/{correlation_id}`, and **23** `k2/reset` (jarvisd-only). It also asserts nothing else was
  published to the node. **Not covered:** 5 config/push, 7 device-scan, 8 device-list,
  9 device-state, 10 camera-credentials (D29 defers), 11 bluetooth-scan, 12 bluetooth-pair,
  16–18 package-*, 19 test-install (cut, D5; ported 2026-10-08), 21 context/query, 22 `jarvis/auth/+/ready`, and
  the verbs `tool_call`, `report_tools`, `enroll_voice`/`verify_voice`, `toggle_command`,
  `invalidate_device_cache`, `device_removed`. The client connects with `clean_session=true`
  (not the node's `false`) so nothing lingers on the broker. **Target gotcha:** CC must hold the
  broker's current credential. On 2026-10-06 the MBP's CC container predated an `.env` change,
  so mosquitto refused CC (CONNACK 5) and every publish was silently dropped; recreating the
  container fixed it. Original notes:
  - a client with `client_id=jarvis-node-<id>`, `clean_session=false`, subscribed to
    `jarvis/nodes/<id>/#` and `jarvis/auth/+/ready` at QoS 1;
  - triggering each CC publish through its HTTP route, then asserting topic, QoS 1,
    retain=false and the payload shape (for example `commands` is a JSON **array**
    `[{"command", "details":{…,"request_id"}}]`);
  - publishing the two response topics back.

  The broker on the MBP is mosquitto on **1884** (container 1883), advertised in `/services` as
  `jarvis-mqtt-broker` (`mqtt://localhost:1884`). Credentials come from
  `GET /api/v0/node/mqtt-credentials` (node auth on CC), so this also needs the CC node fixture.
  Use `github.com/mochi-mqtt/server/v2`'s packets, or a minimal 3.1.1 client. No new dependency
  is allowed without a go.mod change.
- [x] **Public plugin endpoints** on CC (`TestCCNodePlugin`, `TestCCNodeLLMChat`,
  `TestCCSignals`, callbacks in `TestCCMQTTCatalogue/callback`). `/node/llm/chat` is shape-only
  against the real model, not the fake LLM. Original notes: `/api/v0/node/inbox-item`,
  `/api/v0/node/push-notification`, `/api/v0/node/llm/chat`, `/api/v0/callbacks` and
  `/api/v0/signals`.
  - They need the CC node fixture (`X-API-Key: node_id:node_key` plus a CC `nodes` row). The
    `/signals` route also takes app credentials (node-or-app auth, docs/cc/00 §3.1).
  - `/node/llm/chat` needs the fake LLM to be deterministic. `push-notification` goes through
    notifications, so assert only CC's response, or add a notifications inbox read.
  - D4/D5/D6 change auth on some of these. Freeze the Python behaviour first, then mark the
    changes as divergences.
- [x] Node `X-API-Key` auth errors on CC (`TestCCNodeAuth`).
- [x] `/internal/validate-household-access` and `/internal/users/batch`: covered by
  `TestAuthInternalHouseholdAccess` and `TestAuthInternalUsersBatch` (see the jarvis-auth section).

Fakes from Phase 0 item 2: the **fake MQTT node** exists (`cc_mqtt.go`). The **fake LLM** is
not needed: jarvisd's CC calls the llm module in process, so there is no CC→LLM wire left to
freeze (the llm HTTP API is frozen by `llm_test.go`), and aiming legacy CC at a fake would mean
re-registering services on the target. The **fake relay** is `notifications_relay_test.go`.

### 0.6 closed (2026-10-07)

The five leftovers listed here before are done, each green against the MBP legacy stack (after
restarting its loki, logs, notifications, CC and recipes containers) and against a throwaway
jarvisd: CC media proxy and mobile audio (`cc_media_test.go`), the voice hot path and admin
traces (`cc_voice_test.go`), the uncovered CC node routes (`cc_node_routes_test.go`), the
uncovered MQTT rows and verbs (`cc_mqtt_rows_test.go`), and the fake relay
(`notifications_relay_test.go`). See the coverage table above.

What stays uncovered, and why:

- **Row 21 `context/query`.** Its only publisher is the phone-call planning step, which needs an
  LLM turn with phone calls enabled; no deterministic trigger.
- **Row 22's live publish on legacy.** The token exchange must reach an endpoint the MBP's CC
  container can POST to; the subtest needs `JARVIS_CONTRACT_CALLBACK_HOST` and skips without
  it. It runs on jarvisd, where the SSRF fence (D4) puts the endpoint in the LAN
  `provider_base_url` mode, so the callback host must then be a **LAN address** of the test
  host (e.g. `<lan-ip>`), not `127.0.0.1`. (`TestOCRFlowJobs/callback` takes either; jarvisd signs its callbacks with its own app client,
  `<home>/app-key`.)
- 10 camera-credentials (deferred, D29), 19 test-install (cut, D5; superseded 2026-10-08: ported, with no
  contract test because it needs a live Forge share code, see docs/STATUS.md).

## Running against jarvisd (parity)

A contract test proves parity once the same test passes against jarvisd. During the strangler
phase jarvisd serves only some listeners, so point the suite at it with a separate env file and
skip the rest:

> Superseded: jarvisd now serves every listener. Run the whole suite against a throwaway `jarvisd serve`
> with its own `--home`, shifted ports and `JARVIS_CONTRACT_IMPL=jarvisd` (the recipes and admin rows below).

```bash
JARVIS_HOME=$(mktemp -d) JARVIS_PORT_CONFIG=17700 JARVIS_CONFIG_ADMIN_TOKEN=tok JARVIS_MDNS=0 jarvisd serve &
# Registry rows for services jarvisd doesn't serve yet (here: the Python ones), e.g.
curl -X POST -H 'X-Admin-Token: tok' -H 'Content-Type: application/json' \
  -d '{"name":"jarvis-auth","host":"localhost","port":7701}' localhost:17700/services
cat > /tmp/jarvisd.env <<EOT
JARVIS_CONTRACT_HOST=127.0.0.1
JARVIS_CONTRACT_PORT_CONFIG=17700
JARVIS_CONTRACT_AUTH_ADMIN_TOKEN=unused
EOT
JARVIS_CONTRACT_ENV_FILE=/tmp/jarvisd.env scripts/contract.sh -run 'TestConfig|TestHealth/config'
```

| Module | Parity status |
|---|---|
| config | `TestConfigInfo`, `TestConfigServices` (all URL styles, 422), `TestConfigServiceByName`, `TestHealth/config` pass against jarvisd (2026-10-06). `/settings` and `/v1/services/*` wait for the auth module (superuser JWT). |
| notifications | All 7 `TestNotifications*` pass against the Go module (2026-10-06), served alone by a test-only harness until main.go wires it: `internal/modules/notifications/parity_test.go` (build tag `parity`) runs it through `module.Runner`, validating apps against the MBP's jarvis-auth (`/internal/app-ping`, via `ssh -L 27701:localhost:7701`) and JWTs with its HS256 `AUTH_SECRET_KEY`. Env: `JARVIS_CONTRACT_HOST=127.0.0.1 JARVIS_CONTRACT_PORT_AUTH=27701 JARVIS_CONTRACT_PORT_NOTIFICATIONS=27712`; see the file header. |
| whisper (stt) | `TestWhisperTranscribe` (5), `TestWhisperVoiceProfiles`, `TestHealth/whisper` and `TestSettingsAppAuth/whisper` pass against the Go module (2026-10-06) through `internal/modules/stt/parity_test.go` (build tag `parity`), twice: with an in-process fake whisper-server and tone stand-in speaker model, and with a real whisper-server (b5454, tiny.en) plus the real ERes2Net extractor (`JARVIS_PARITY_WHISPER_URL`, `JARVIS_SHERPA_MODELS`). No `Jarvisd()` branches were needed: D34 keeps the `samples` shape (`size_bytes` is the voiceprint's), and the contract's 3 s sine passes the D37 gate. Env: `JARVIS_CONTRACT_HOST=127.0.0.1 JARVIS_CONTRACT_PORT_WHISPER=27706 JARVIS_CONTRACT_IMPL=jarvisd` + the auth admin token; see the file header. |
| ocr | All 9 `TestOCR*` pass against the Go module (2026-10-06), twice with tesseract and once without (`JARVIS_PARITY_TESSERACT=-`), through `internal/modules/ocr/parity_test.go` (build tag `parity`). It validates apps against a legacy jarvis-auth's `/internal/app-ping` and user JWTs against its `/auth/me`. Env: `JARVIS_CONTRACT_HOST=127.0.0.1 JARVIS_CONTRACT_PORT_OCR=27031 JARVIS_CONTRACT_IMPL=jarvisd JARVIS_CONTRACT_CALLBACK_HOST=127.0.0.1` (plus `JARVIS_CONTRACT_PORT_AUTH` if the auth is tunnelled); see the file header. |
| cc (5a: nodes + MQTT) | Against the real `jarvisd` binary (all listeners on 277xx, broker `JARVIS_MQTT_ADDR=127.0.0.1:21884`, `JARVIS_CONTRACT_MQTT_PORT=21884`, `JARVIS_CONTRACT_CC_ADMIN_KEY` = jarvisd's `ADMIN_API_KEY`, 2026-10-06): `TestCCNodeAuth`, `TestCCNodeCreateAndHeartbeat`, `TestCCNodeMQTTCredentials`, `TestCCNodeSettingsRequestsList`, `TestHealth/command-center`, `TestSettings*/command-center`, and the 5a subtests of `TestCCMQTTCatalogue` (settings_request, k2_provision, update_node_config, preview_led_pattern, ambient_noise_and_verify, action, factory_reset, no_stray_publishes) pass. Still failing until their sub-phase: callback (13), routine_sync_and_run_now (08), bluetooth (07), command_data route (12), `TestCCSignals` (10). `Jarvisd()` branches (decided divergences): per-node broker credentials from `/node/mqtt-credentials` (`DialMQTTNode`, D4); no `trusted` in published details (D4/D7); `/device-control-results` needs the node key (D4); no `adapter_hash` in NodeResponse (D9); `include_values`/`user_id` in the node's pending settings list (D40 Q8); 403 for another household on the settings `/result` poll and the ambient-noise trigger (D4/D5). |
| cc (5c/5d) | Against the real `jarvisd` binary (same 277xx setup, 2026-10-07; `RELAY_URL` set to a dead address so pushes queue): the formerly pending `TestCCMQTTCatalogue` subtests callback, routine_sync_and_run_now, bluetooth_fire_and_forget and command_data_request_response pass, as does all of `TestCCSignals`; the whole non-model suite (auth, config, logs, notifications, ocr, cc, health, settings: 62 top-level tests, `-skip 'TestLLM|TestTTS|TestWhisper|TestCCNodeLLMChat|TestRecipes'`) is green. `Jarvisd()` branch: `/signals` app auth is in process, so a valid app gets 400 "household_id required…" and unknown credentials 401, where legacy 502'd on every app call (its LEGACY-BUG). |
| cc (5b: voice + plugin API) | `TestCCNodeLLMChat` (real Qwen3-4B on the live label via the model manager), `TestCCDateContext` and `TestCCNodePlugin` pass against the real `jarvisd` binary (same 277xx setup, 2026-10-06), and every 5a CC test still passes. `Jarvisd()` branches (decided divergences): `/generate/date-context` without a timezone fills `user_timezone`/`is_dst` with UTC (D40 03.Q11), and an unknown zone falls back to UTC instead of the legacy 500 (D8). |
| cc (0.6 leftovers) | Against a throwaway `jarvisd` (all listeners on 477xx, broker 41884, Qwen3-4B on CPU, Kokoro, whisper base.en, `relay.url` at the fake relay, `JARVIS_CONTRACT_CALLBACK_HOST` = the box's LAN address; 2026-10-07): `TestCCMediaTTS`, `TestCCMediaTranscribe`, `TestCCMobileAudio`, `TestCCNodeVoiceEnrollment`, `TestCCVoice`, `TestCCProvisioning`, `TestCCAdminNodesPatchAndList`, `TestCCReleasesLatest`, `TestCCNodeUpdateTasks`, `TestCCMQTTRows` (incl. row 22's live publish) and `TestNotificationsRelay` pass twice; the whole suite is green except `TestOCRFlowJobs/callback`, which needs `JARVIS_APP_ID`/`JARVIS_APP_KEY` on the target (unset there). Parity bugs fixed on the way: A1/A2 `/mobile/stt` and `/mobile/tts` were never ported (404); a `tool_call`'s `request_id` differed from its `reply_request_id`. `Jarvisd()` branches (decided divergences): empty TTS text 400 (D8); M5 without a profile and a repeated V6 delete 404 (D8); M4 without a pending V7 start and V10 by another user 403 (D4); V1 adds `recognition_enabled` (D35/M14); acknowledge keywords are word-bounded (M5); `/conversation/end` evicts the conversation (D40 01.Q2); provisioning for a non-member household 403 (D4/D5); the relay push is queued (`pending`, D31) and registers for a JWT; package-install carries `pantry_url` (D48); an http `exchange_url` is refused (SSRF fence, D4); node auth on the result sinks and no `trusted` (D4/D7). |
| admin | `TestAdminGate`, `TestAdminBFF` (`admin_test.go`, docs/admin/00-inventory.md §9) pass against a throwaway `jarvisd` binary (all listeners on 377xx, `JARVIS_CONTRACT_PORT_ADMIN=37710`, 2026-10-07). **jarvisd-only**: legacy jarvis-admin (Fastify) is replaced, not ported, so there is no Python oracle; the shapes freeze what the embedded SPA consumes (`web/admin/src/api`). Covered: login through `/api/auth/login`; the gate on BFF, pass-through and unknown `/api` paths (401 `Missing or invalid Authorization header` / `Invalid or expired token`, 403 `Superuser access required`); the bootstrap list (`setup-status`, reduced `/api/setup/state`, login error); `/api/settings` (AggregatedSettingsResponse + `display_name`, exact admin scope metadata including `household_scoped` and each setting's `screen`, optional named household values/count, `?service=`, 404, a no-op PUT); `/api/admin/users` (= `/superuser/users`); `/api/llm/v1/hardware`; `/api/traces` (list, cc's 400 validation body, 404 `Trace not found`); the superuser `/api/setup/state`; a superuser's JSON 404 `Not Found`. Skips unless `JARVIS_CONTRACT_IMPL=jarvisd`. |
| recipes | Every `TestRecipes*` plus `TestHealth`/`TestSettingsAppAuth` pass against a throwaway `jarvisd` binary (all listeners on 617xx, recipes 61030, broker 61884, own home, mDNS/browser off; 2026-10-08, R10) twice, and the slow tier (`JARVIS_CONTRACT_RECIPES_SLOW=1`: `TestRecipesMealPlanGenerate`, `…GroceryMatchJob`, `…FromImageJob` with `JARVIS_CONTRACT_RECIPES_PHOTO`) with Qwen3-8B on CPU (`llm.live.model` an absolute path, recipes `llm.background_model_name=live`) and tesseract. Same day, the same set is still green against the MBP legacy server (twice; slow tier minus photo import, which the MBP cannot run). No new divergences: the `Jarvisd()` branches listed in the recipes section above are the whole set. |
| tts | All 5 `TestTTS*`, `TestHealth/tts` and `TestSettingsAppAuth/tts` pass against the Go module (2026-10-06) with real Kokoro (`kokoro-multi-lang-v1_0`, bm_george), through `internal/modules/tts/parity_test.go` (build tag `parity`), apps and JWTs checked against the MBP's jarvis-auth via `ssh -L 27701:localhost:7701`. Env: `JARVIS_CONTRACT_HOST=127.0.0.1 JARVIS_CONTRACT_PORT_AUTH=27701 JARVIS_CONTRACT_PORT_TTS=27707`; see the file header. |
