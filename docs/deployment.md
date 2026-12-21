# Deployment

Run a single instance per database. Build on a compatible host with Go 1.26.11 or newer and Node.js 24. Use npm ci and npm run build. Ship bin/gatekeeper, the two emblem PNGs in apps/bot/src/cap, package.json, package-lock.json and the license files. Run npm ci --omit=dev in the release directory if Cap is enabled. Keep the existing reviewed assets outside the release and point ASSETS_DIR at them.

Create a private .env in the working directory with absolute paths. Run gatekeeper migrate only for new installations or reviewed migrations while stopped. Run gatekeeper check to verify the schema, board bank, local Cap generator and legacy queues. The check does not register a webhook.

Proxy the public webhook and Mini App routes over HTTPS to the loopback port, including all subpaths, Origin, Authorization and Telegram secret headers. Disable caching and interactive proxy challenges. Configure the Main Mini App in BotFather.

## PM2

Adapt ecosystem.config.json to the deployment directory and process name. Use the dedicated service user for pm2 start ecosystem.config.json and pm2 save. Verify the executable path, stable PID, runtime_ready marker and getWebhookInfo for the expected bot.

For an existing appsvc installation, ops/apply-release.sh takes a staged release path, PM2 process name, previous ecosystem file and Linux binary SHA-256. The staged file is named gatekeeper.go1. This helper assumes the existing /guard/verify path, an explicit WEBHOOK_PORT and PM2 at /usr/local/bin/pm2. It saves the previous process config, stops only the named app, takes a checked snapshot and restores the prior process on failed startup checks.

## Backups and rollback

Run gatekeeper backup /absolute/private/directory for a consistent SQLite snapshot. Keep backups private and rotate them according to local policy. For rollback, drain pending activity, stop the new process and start only the named app from previous.config.json. Preserve the current database. Restoring a snapshot discards subsequent changes and requires separate reconciliation.
