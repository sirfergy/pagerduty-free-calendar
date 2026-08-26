# PagerDuty Free Calendar

A small calendar relay that makes PagerDuty on-call events appear **Free** in
Outlook. It fetches a private PagerDuty ICS feed and changes only the
availability-related properties in each `VEVENT`:

```text
TRANSP:TRANSPARENT
X-MICROSOFT-CDO-BUSYSTATUS:FREE
X-MICROSOFT-CDO-INTENDEDSTATUS:FREE
```

All event identifiers, times, descriptions, and other calendar data are
preserved.

## Run on Synology

1. Download this repository to the Synology NAS.
2. Copy `.env.example` to `.env`.
3. Set `PAGERDUTY_ICS_URL` to the private PagerDuty subscription URL.
4. Generate the public path token:

   ```sh
   openssl rand -hex 32
   ```

   Set the output as `PUBLIC_TOKEN`.
5. Start the container:

   ```sh
   docker compose up -d --build
   ```

The process listens on port `8080`. The health endpoint is `/healthz`; it
checks only that the process can serve requests and deliberately does not
contact PagerDuty.

The service caches a successful response for 15 minutes. If PagerDuty is
temporarily unavailable, it serves the last successful calendar for up to
24 hours rather than making Outlook discard a refresh.

## Connect the Cloudflare Tunnel

The default Compose configuration binds only to Synology's loopback interface.
If `cloudflared` runs directly on the Synology host, route a hostname to:

```text
http://localhost:8080
```

If `cloudflared` runs in Docker, attach both services to the same explicitly
named external Docker network, remove the `ports` entry from `compose.yaml`, and
route to:

```text
http://calendar-relay:8080
```

For example, add this to the calendar service and use the existing network name
from the `cloudflared` Compose project:

```yaml
services:
  calendar-relay:
    networks:
      - cloudflare

networks:
  cloudflare:
    external: true
    name: your-existing-cloudflare-network
```

The calendar hostname must not require Cloudflare Access authentication because
Outlook cannot complete an interactive login. If the zone has a wildcard Access
policy, add a bypass for this hostname.

The subscription URL is:

```text
https://calendar.example.com/calendar/<PUBLIC_TOKEN>.ics
```

The path token is the endpoint's access control. It will appear in Cloudflare
request logs, so treat it as a secret and rotate it if needed.

## Subscribe from Outlook

1. Remove the existing direct PagerDuty calendar subscription. Keeping both
   subscriptions produces duplicates, and the original events remain Busy.
2. In Outlook, choose **Add calendar** → **Subscribe from web**.
3. Paste the relay URL and name the calendar.
4. Verify one event in Scheduling Assistant. It should appear as Free.

Outlook controls its own subscription refresh schedule, so feed changes are not
instantaneous. If availability behavior changes later, remove and re-add the
subscription to force a clean import.

## Configuration

| Variable | Required | Description |
| --- | --- | --- |
| `PAGERDUTY_ICS_URL` | Yes | Private HTTPS PagerDuty ICS URL. |
| `PUBLIC_TOKEN` | Yes | A 32–128 character URL-safe path token. |

The application does not log request paths, calendar contents, or the upstream
URL. Network errors are reduced to secret-safe categories before logging.

## Container images

CI publishes `linux/amd64` and `linux/arm64` images to:

```text
ghcr.io/sirfergy/pagerduty-free-calendar
```

If the GHCR package is private, either make the package public or authenticate
Synology Container Manager to GHCR. Building through `docker compose up
--build` does not require registry access.
