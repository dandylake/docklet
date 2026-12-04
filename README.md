# Docklet

A lightweight, self-hosted Docker manager: one Go binary, no database. It runs as a panel with a built-in agent for the machine it's on.

This is milestone 1 ("Core") plus the dashboard. It covers the dashboard (host usage, top consumers, events, needs attention, reclaimable space and prune), containers (list, detail, live logs, console, stats), images, volumes, networks, first-run setup, sign-in with two-factor codes, and Settings · Security. The full plan is in [docs/SPEC.md](docs/SPEC.md); what M1 builds is in [docs/PLAN.md](docs/PLAN.md), and the plan for milestone 2 (Files) in [docs/PLAN-M2.md](docs/PLAN-M2.md).

## Run it

```bash
docker compose up -d
docker logs docklet 2>&1 | grep -A3 "Setup code"
```

Open `http://<this machine>:9000`, enter the setup code, create the admin account and turn on two-factor sign-in.

To skip the setup screen, set both `DOCKLET_EMAIL` and `DOCKLET_PASSWORD` (12+ characters) in `docker-compose.yml`.

The dashboard reads the host's network counters and the free space on Docker's disk through two read-only mounts in `docker-compose.yml`: `/proc:/host/proc:ro` and `/var/lib/docker:/host/docker-root:ro`. Without them those figures show "—"; everything else works.

### Behind HTTPS

Don't expose port 9000 to the internet. `deploy/` puts Caddy in front:

```bash
# https://localhost with Caddy's local CA
docker compose -f docker-compose.yml -f deploy/compose.https.yml up -d

# a public domain with a Let's Encrypt certificate
DOCKLET_DOMAIN=docklet.example.com DOCKLET_TLS= \
  docker compose -f docker-compose.yml -f deploy/compose.https.yml up -d
```

The override stops publishing Docklet's own port. It sets `DOCKLET_TRUSTED_PROXIES` to Caddy's network, so Docklet reads the client IP and HTTPS from Caddy's headers and from no one else. For any other proxy or tunnel, set `DOCKLET_TRUSTED_PROXIES` to its address.

## Settings

| Variable | Default | Meaning |
| --- | --- | --- |
| `DOCKLET_ADDR` | `:9000` | Listen address |
| `DOCKLET_STATE` | `/state` | State directory: admin account, sessions, keys, activity log. Keep it on a volume. |
| `DOCKLET_SECRET` | generated, kept in state | Key for signing cookies and encrypting the 2FA secret |
| `DOCKLET_EMAIL`, `DOCKLET_PASSWORD` | none | Preset admin; skips setup. Both or neither. |
| `DOCKLET_TRUSTED_PROXIES` | none | IPs or CIDRs whose `X-Forwarded-For` and `X-Forwarded-Proto` are believed |
| `DOCKER_HOST` | `unix:///var/run/docker.sock` | Docker endpoint |
| `DOCKLET_HOST_PROC` | `/host/proc` | Where the host's `/proc` is mounted, for the dashboard's network figures |
| `DOCKLET_DOCKER_ROOT` | `/host/docker-root` | Where Docker's data directory is mounted, for the dashboard's disk figures |

`DOCKLET_ROOTS`, `DOCKLET_STACKS` and `DOCKLET_MAX_EDIT_MB` are read already but are used by later milestones (files, stacks, editor).

## Lost your authenticator and recovery codes?

On the server:

```bash
docker exec docklet docklet reset-2fa
```

This turns two-factor sign-in off. Sign in with your password and set it up again in Settings · Security.

## Develop

Requires Go 1.26 and Node 22.

```bash
make dev        # Go on :9000 and Vite on :5173 against your Docker; open http://localhost:5173
make dev-fake   # the same against a fake engine seeded with the design boards' data
make test       # go vet, go test -race, tsc, vitest
make build      # bin/docklet with the UI embedded
make image      # docker build -t docklet .
```

`make proxy-test-up` starts a throwaway Docklet behind Caddy with a 100 MB cap on request bodies, at https://localhost:9443, from the `docklet:m2` image (`make image IMAGE=docklet:m2`; set `DOCKLET_IMAGE` for another). It's for checking that big uploads get through such proxies. `make proxy-test-down` removes it and its volumes.

`docs/design-diff.md` lists where the screens knowingly differ from the design boards, and why.
