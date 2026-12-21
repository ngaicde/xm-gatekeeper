# Go backend

Go owns Telegram delivery through telego, the HTTP listener, verification decisions, scheduling and SQLite. The Mini App remains TypeScript. Its build writes the embedded page in web/. The Cap SDK needs Node.js when browser verification is enabled. Each invocation receives the scoped challenge input via stdin, with no bot credentials in its process environment.

## Delivery and recovery

Webhook requests require the configured secret. Polling and webhook delivery share the same projection and transaction. Updates are acknowledged after insertion into the SQLite inbox. The polling offset commits with the batch. Ordinary group messages are matched in memory. Telegram usernames are retained for up to 30 days for moderation and confirmed live before use.

One process holds a SQLite side-file lock. The scheduler handles inbox events and advances pending requests every half second. A failed Telegram operation can be retried, so a crash between delivery and persistence can produce duplicate messages. Review failed inbox rows and PM2 logs after outages.

The four original migration checksums are preserved. Go stores pending deliveries and hashed callback options under go_req keys in runtime_state. Older runtimes do not understand these records. Drain both inbox and verification work before changing versions.

## Tests

Run npm ci, build the demo assets and board bank as described in the README and run go test ./... and go vet ./... . The tests use isolated SQLite files, a fake Telegram HTTP transport and the real Cap generator. They do not contact a live bot. The prior TypeScript suite remains in Git history at 7d23238.
