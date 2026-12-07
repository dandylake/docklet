# Working on Docklet

## Develop

Requires Go 1.26 and Node 22.

```bash
make dev        # Go on :9000 and Vite on :5173 against your Docker; open http://localhost:5173
make dev-fake   # the same against a fake engine seeded with the design boards' data
make test       # go vet, go test -race, tsc, vitest
make test-docker  # container file and docker CLI tests against your Docker (needs alpine:3.22 pulled)
make build      # bin/docklet with the UI embedded
make image      # docker build -t docklet .
```

To run Compose with an image built from your checkout instead of the published one:

```bash
docker compose -f docker-compose.yml -f compose.dev.yml up -d --build
```

`make proxy-test-up` starts a throwaway Docklet behind Caddy with a 100 MB cap on request bodies, at https://localhost:9443, from the `docklet:m2` image (`make image IMAGE=docklet:m2`; set `DOCKLET_IMAGE` for another). It's for checking that big uploads get through such proxies. `make proxy-test-down` removes it and its volumes.

## Docs

- [docs/SPEC.md](docs/SPEC.md): the full plan, decisions and open questions.
- [CONTEXT.md](CONTEXT.md): the words the code, docs and UI use for Docklet's parts.
- [docs/PLAN.md](docs/PLAN.md), [docs/PLAN-M2.md](docs/PLAN-M2.md), [docs/PLAN-M3.md](docs/PLAN-M3.md), [docs/PLAN-M4.md](docs/PLAN-M4.md), [docs/PLAN-M5.md](docs/PLAN-M5.md), [docs/PLAN-M6.md](docs/PLAN-M6.md), [docs/PLAN-SEARCH.md](docs/PLAN-SEARCH.md): what each milestone or step builds.
- [docs/design-diff.md](docs/design-diff.md): where the screens knowingly differ from the design boards, and why.

## Release

CI (`.github/workflows/ci.yml`) runs `make test`, the real-Docker tests and an amd64 + arm64 image build on every pull request. `.github/workflows/release.yml` runs the same tests on every push to `main` and on version tags, then pushes the image to `ghcr.io/dandylake/docklet`:

| Push | Image tags | Also |
| --- | --- | --- |
| `main` | `edge` | |
| tag `v0.3.0` | `0.3.0`, `0.3`, `latest` | GitHub Release with generated notes |
| tag `v0.3.0-rc.1` | `0.3.0-rc.1` | GitHub prerelease |

To release: `git tag v0.3.0 && git push origin v0.3.0`.
