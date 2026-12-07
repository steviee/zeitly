`npm run build` in `web/` writes the parent app to `app/` here; the Go server
embeds it. Without a build the server answers /app/ with a hint.
