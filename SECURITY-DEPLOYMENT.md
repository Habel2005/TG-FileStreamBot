# TG-FileStreamBot private gateway

This checkout requires the matching [People Library gateway and rollout guide](https://github.com/Habel2005/people-library/blob/main/SECURITY-DEPLOYMENT.md). Deploy the pair in a maintenance window. Keep the old public bot offline once cutover begins. Existing Telegram messages, filenames, legacy hash inputs and the URL format stay unchanged.

## Docker Space settings

Use the supplied Dockerfile on port 7860. Keep the entrypoint. Set the following in the [Space settings](https://huggingface.co/docs/hub/spaces-overview#managing-secrets-and-environment-variables).

* Store API_ID, API_HASH, BOT_TOKEN, LOG_CHANNEL, ALLOWED_USERS and MEDIA_GATEWAY_SECRET as private runtime secrets. Keep your existing bot, private channel and any MULTI_TOKEN1, MULTI_TOKEN2 worker secrets. Use a comma-separated list of positive Telegram user IDs in ALLOWED_USERS. Missing, empty and malformed values prevent startup.
* Generate MEDIA_GATEWAY_SECRET once with `openssl rand -hex 32` in a private terminal. Install the same lowercase hex secret on Express. Do not add it to links, CLI flags, client code or images.
* Set HOST to the exact HTTPS origin that Express uses for MEDIA_UPSTREAM_ORIGIN. Keep HASH_LENGTH unchanged (default 6). Protect every former deployment or retire it. Express can recognize old hostnames with MEDIA_LEGACY_ORIGINS.
* Set TLS_TERMINATED_BY_PROXY=true only if a trusted ingress terminates HTTPS and hides the private HTTP container port. Require HTTPS at that edge and use HTTPS from Express. Do not expose the container port directly. Do not trust client-supplied proxy headers. Disable shared caches and request URL, query, header and body logging at the edge. Purge previously public cached media.
* Use LOCKDOWN_MODE=true for rollout. Set ENABLE_USERBOT=false and omit USER_SESSION. Explicitly enabling the personal session can grant bot admin rights. Do not run the separate interactive session generator on a host that captures terminal output.
* Keep existing TRANSCODE_ENABLED and TRANSCODE_HEIGHT. Use a dedicated private CACHE_DIR (default /app/cache) owned by one process. CACHE_MAX_MB defaults to 5120. Use a filesystem quota with space for active readers, HLS, temporary files and sessions. Do not expose these directories.

## Verification and rollback

1. Deploy this version in lockdown. With otherwise valid configuration, GET / stays healthy, media returns 503 and Telegram clients stay offline. Changing environment settings requires restarting every instance. Invalid required secrets can prevent startup.
2. Deploy the corresponding Express code and owner configuration in lockdown. Enable the hardened bot first, then Express. Never run an old hash-only instance alongside it.
3. Verify a correct legacy URL alone returns 401 or 429 even after a cache hit. Public HLS playlists and segments require the same credential. The former public /hls-source route returns 404. FFmpeg uses a private keyed loopback listener. Only the gateway should send X-Media-Gateway. Telegram link buttons open raw URLs and are intentionally denied. Paste the permanent URL into the application.
4. Check authorized and unauthorized synthetic Telegram submissions and playback through the owner session. Logs on stdout include sender, original message and destination IDs. Keep logs private. Space logs are ephemeral, may be sampled and are unsuitable as a permanent audit trail.
5. For emergencies, block ingress and stop existing processes immediately, then restart both services with LOCKDOWN_MODE=true. Rotate compromised secrets on both hosts before reopening. Review pending updates before enabling the bot. Roll back only to hardened versions or remain offline. Never reopen hash-only access.

Local checks require Go 1.26.12 or newer. Run `go test ./...`, `go vet ./...`, `go build ./cmd/fsb` and `govulncheck ./...`. The optional FFmpeg test uses a synthetic clip, libx264 and loopback. No real credentials or Telegram connection are needed.
