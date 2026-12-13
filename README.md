# bitsmith.cc

Devon Smith's site. A single Go binary serves the pages, keeps photos and feeds in a SQLite file, and is meant to run on the same machine as the rest of the self-hosted apps.

It does not call out to a website builder, a form host, or a font CDN.

## What you get

- Home, About, Projects, Apps, Photos, News, and Contact
- A password-protected admin page for photos, RSS/Atom feeds, projects, and the app list
- Resized photos with thumbnails. GPS and other EXIF are stripped on upload. A camera date is kept when the file has one, and orientation is applied.
- Feeds fetched on the server, on a schedule, so the browser never has to request them. A feed that fails keeps its old stories and shows the error in the admin.
- Dark by default, with a light theme toggle stored in a cookie

SearXNG is not included. Trilium is spelled with one L and linked to `https://trilium.bitsmith.cc`. The other app addresses are the ones from the previous site, including Mealie at `https://mail.bitsmith.cc`. Change any of them from the admin if a host was a typo.

The phone number is off unless you set `CONTACT_PHONE`. The contact form is off unless you set `CONTACT_FORM=true`. Messages then stay in the database. Nothing is emailed.

## Stack

- Go, `net/http`, and `html/template`
- SQLite via [modernc.org/sqlite](https://pkg.go.dev/modernc.org/sqlite) (no C compiler)
- [imaging](https://github.com/disintegration/imaging) for resize and re-encode
- [gofeed](https://github.com/mmcdole/gofeed) for RSS and Atom
- Fonts and app icons are files in the image. See `THIRD_PARTY.txt`.

The public pages work without JavaScript. The photo lightbox is the only script, and without it a photo still opens on its own.

## Run it

Install Docker, then from this directory:

```sh
cp .env.example .env
```

Edit `.env` and set `ADMIN_PASSWORD` to something at least 12 characters long. Then:

```sh
docker compose up -d --build
```

Open `http://127.0.0.1:8080`. The admin is at `http://127.0.0.1:8080/admin`.

The published port is bound to `127.0.0.1` by default, which is what you want when Caddy, nginx, or a Cloudflare tunnel runs on the same machine. Set `BIND_ADDR=0.0.0.0` only if another machine has to reach the container port.

Logs:

```sh
docker compose logs -f web
```

Stop:

```sh
docker compose down
```

`down` does not delete the volume. Photos and the database stay.

### Without Docker

Go 1.26 or newer:

```sh
export ADMIN_PASSWORD='a long password here'
export SITE_URL='http://localhost:8080'
export DATA_DIR="$PWD/data"
go run ./cmd/bitsmith
```

## Environment

| Variable | Default | |
| --- | --- | --- |
| `ADMIN_PASSWORD` | required | Admin login. At least 12 characters. Changing it and restarting signs out existing sessions. |
| `HOST_PORT` | `8080` | Port on the host. The process inside the container always listens on 8080. |
| `BIND_ADDR` | `127.0.0.1` | Address the host port is bound to. |
| `SITE_URL` | `http://localhost:8080` | Public origin, no trailing path. Used for canonical links, the sitemap, and whether the session cookie is `Secure`. |
| `COOKIE_SECURE` | follows `SITE_URL` | Set `true` or `false` to override. Production behind HTTPS should leave this empty and set `SITE_URL=https://bitsmith.cc`. |
| `DATA_DIR` | `/data` in Docker | SQLite database, photos, and any uploaded icons. |
| `CONTACT_EMAIL` | `Devon@bitsmith.cc` | Shown on the contact page. |
| `CONTACT_LOCATION` | `Chattanooga, TN` | Shown on the contact page and in the footer. |
| `CONTACT_PHONE` | empty | Shown only when set. |
| `CONTACT_FORM` | `false` | `true` stores messages in SQLite and lists them in the admin. |
| `FEED_REFRESH_MINUTES` | `30` | Clamped between 5 and 1440. A new feed is also fetched immediately. |
| `TRUST_PROXY` | `false` | Set `true` behind Cloudflare or your own proxy so login rate limits use the visitor IP. Leave it false if port 8080 is reachable directly, or someone can spoof the header. |

`docker compose` reads `.env` for these. Do not commit that file.

## Admin

`/admin` asks for the password. Five wrong tries in fifteen minutes lock that IP out for the rest of the window. The session cookie is HTTP-only, `SameSite=Lax`, hashed at rest, and lasts fourteen days.

From there you can:

- Upload, caption, reorder, and delete photos. JPEG, PNG, WebP, and GIF (first frame). 25MB max. The stored file is at most 2400px on the long edge, plus a thumbnail.
- Add, edit, refresh, reorder, and delete feeds.
- Add, edit, reorder, and hide projects. With none visible, the projects page keeps the empty-state joke.
- Edit the app directory, including the icon, the tag, and whether it is visible. A custom icon can be a small SVG, PNG, JPEG, or WebP. SVG uploads that contain scripts are rejected.

## Photos and location data

Uploads are decoded and encoded again. The new file has no EXIF, so GPS coordinates are not kept. Orientation is applied first, so a phone photo is not sideways. If the original had a capture time, that date is stored as text and can be shown under the photo. It is not a location.

## Feeds

The server downloads the feed, parses RSS or Atom, and stores the title, link, date, and a plain-text snippet. HTML in the feed is not rendered. Each feed keeps up to 40 items. The public page shows the newest 60 across the enabled feeds, and can filter by source.

A timeout, a bad status, or a file that is not a feed is saved as an error on that feed. Older items stay. The public page says a feed didn't answer instead of failing the whole page.

The server will fetch any `http` or `https` URL you save, including one on your LAN. The admin password is what keeps that in your hands.

## Data and backups

Everything persistent is in the `bitsmith_bitsmith-data` volume:

- `bitsmith.db` (SQLite)
- `photos/`
- `icons/` for any custom app icons

Back up by copying that directory while the site is stopped, so SQLite is not mid-write:

```sh
docker compose stop web
docker run --rm \
  -v bitsmith_bitsmith-data:/data:ro \
  -v "$PWD":/backup \
  alpine \
  tar czf /backup/bitsmith-$(date +%F).tgz -C /data .
docker compose start web
```

Restore into an empty volume:

```sh
docker compose stop web
docker run --rm \
  -v bitsmith_bitsmith-data:/data \
  -v "$PWD":/backup \
  alpine \
  sh -c 'rm -rf /data/* && tar xzf /backup/bitsmith-YYYY-MM-DD.tgz -C /data'
docker compose start web
```

If you run the binary yourself, `DATA_DIR` is the directory to archive. Copy it the same way, with the process stopped.

## Reverse proxy and Cloudflare

Terminate TLS on the proxy. The container speaks plain HTTP on port 8080. Set:

```
SITE_URL=https://bitsmith.cc
TRUST_PROXY=true
```

Leave `BIND_ADDR` at `127.0.0.1` when the proxy is on the same machine. Allow uploads of at least 30MB (`client_max_body_size` in nginx).

### Caddy

```
bitsmith.cc {
	reverse_proxy 127.0.0.1:8080
}
```

### nginx

```
server {
	listen 443 ssl;
	server_name bitsmith.cc;
	client_max_body_size 30m;

	location / {
		proxy_pass http://127.0.0.1:8080;
		proxy_set_header Host $host;
		proxy_set_header X-Real-IP $remote_addr;
		proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
		proxy_set_header X-Forwarded-Proto $scheme;
	}
}
```

### Cloudflare

- Proxy the DNS record (orange cloud) if you want Cloudflare in front.
- SSL/TLS mode **Full (strict)** when the origin has a real certificate, otherwise **Full**. Do not use Flexible.
- `TRUST_PROXY=true` so the login limit sees `CF-Connecting-IP`.
- HTML is sent as `Cache-Control: private, no-cache` because the theme cookie changes the page. Let Cloudflare cache `/static/` and `/photos/`. Do not cache `/admin`.
- The app does not need WebSockets.

## Updating

```sh
git pull
docker compose up -d --build
```

The volume is not replaced. Take a backup first if you care about the photos.

## Develop

```sh
go test ./...
```

Tests cover page copy, login, rate limiting, a photo upload (and that the public file has no EXIF marker), a feed that parses, and a feed that does not answer.

## Decisions worth knowing

- One shared admin password, no accounts. It comes from the environment and is checked with bcrypt. The session id in the cookie is random; the database stores its hash.
- Fresh install seeds the six apps and nothing else. Projects, photos, and feeds start empty.
- Theme defaults to dark. The toggle is a form, so it works without JavaScript.
- App icons are the selfhst/icons SVGs already used on the old site, stored in the repo (CC BY 4.0, see `THIRD_PARTY.txt`).
- Mealie is linked at `https://mail.bitsmith.cc` because that is the URL the old page used. Edit it in the admin if the host should be different.
