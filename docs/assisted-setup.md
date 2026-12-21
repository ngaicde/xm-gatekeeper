# Assisted setup

Follow the [quick start](../README.md#quick-start) on an isolated test bot. Verify the board bank and schema with gatekeeper check. Test the Mini App, a direct join, a join request, a wrong answer, a skip and administrator review before using a live community.

Use the [deployment guide](deployment.md) for PM2 setup and recovery. Keep .env, Telegram credentials, database files and non-public artwork outside source control.

Regenerate the screenshot fixtures with npx tsx scripts/screenshot-pages.ts /tmp/xm-pages after installing development dependencies.
