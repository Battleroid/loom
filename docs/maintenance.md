# Maintenance: dependencies, vulnerabilities and required checks

loom pins exact versions everywhere (Go modules, npm lockfiles, base images, compose images, GitHub Actions by SHA). Nothing moves unless a PR moves it, so two automations propose those PRs and scan for known vulnerabilities.

## What runs automatically

| What | Where | When |
| --- | --- | --- |
| Version updates | `.github/dependabot.yml` | weekly (Mon: Go and npm, Tue: Docker and compose, Wed: Actions) |
| Security updates | Dependabot, same config | as advisories appear |
| `govulncheck ./...` | `security` workflow, job `govulncheck` | every PR, push to `main`, Mondays 05:17 UTC |
| `npm audit --omit=dev --audit-level=high` in `web/canvas` and `sync` | `security` workflow, job `npm-audit` | same |
| Full `npm audit` (dev dependencies too) | same job, report only, never fails | same |

Dependabot security updates must be on (Settings > Code security > Dependabot alerts and Dependabot security updates). Version updates come from the config file alone.

Dependabot groups minor and patch version updates into one PR per ecosystem and directory; majors get their own PR. Security updates are never grouped (the groups apply to version updates only), so a vulnerability fix is always its own PR.

### Not covered, on purpose

- **`@playwright/test`** (and `playwright`, `playwright-core`) is ignored in `test/e2e`. The npm version must equal the Playwright image tag in the Makefile (`PW_IMAGE`, used by `deploy/e2e/run.sh`), which Dependabot cannot see. Bump them together by hand: change `PW_IMAGE`, `test/e2e/package.json`, and run `npm install` in `test/e2e` to refresh the lockfile. The `test` job fails if the three disagree.
- **Node and Go majors.** The `node` image (Dockerfile, `sync/Dockerfile`) ignores major bumps, and the `golang` image ignores major and minor bumps, because they must follow `go.mod` and the Makefile's `NODE_IMAGE`. Do these by hand.
- **Makefile image pins** (`NODE_IMAGE`, `PW_IMAGE`) are not in a Dockerfile or compose file, so Dependabot does not see them. When a Dockerfile Node or Go PR lands, update the Makefile pin to match.
- **The vendored Patchbay kit** (`make vendor-patchbay`), and `loom-backup:v2`, a locally built image.
- **Image CVE scanning** (Trivy, Grype) is not set up: it depends on a vulnerability DB download on every run and gives noisy failures for unfixed OS packages. The base image bumps above, plus `govulncheck` and `npm audit`, cover what the project can fix itself. Add it later if wanted.

## How a dependency PR reaches a release

1. Dependabot opens a PR titled `deps(<ecosystem>): bump ...`. (GitHub Actions bumps use `ci(...)`, a hidden changelog section.) The `pr-title` check accepts both: `deps` and `ci` are allowed types.
2. CI (`test`, `e2e`, `security`) runs on it. Review and squash-merge. Dependabot's own title is the commit message on `main`.
3. release-please reads the `deps` commit and files it under "Dependencies" in `CHANGELOG.md`. A `deps` commit counts as a patch-level change, so release-please opens or updates its `chore: release X.Y.Z` PR. Merging that PR tags the release and `release.yml` pushes new images.

So dependency fixes are not live until the release PR is merged. For a vulnerability fix, merge the Dependabot PR and then the release PR the same day. `ci(...)` bumps never cause a release on their own.

Check that a brand-new title looks right once: the first Dependabot PR should read like `deps(deps): bump ...` (npm, gomod) or `deps(docker): ...`. If `pr-title` ever rejects one, edit the title in the PR.

## Branch protection: checks to require

The repo settings are yours to change. Settings > Branches > rule for `main` > "Require status checks to pass before merging", then add these checks (they appear after the workflows have run once):

- `test` (ci)
- `e2e` (ci)
- `govulncheck` (security)
- `npm-audit (web/canvas)` and `npm-audit (sync)` (security)
- `conventional` (pr-title)

Also turn on "Require branches to be up to date", and allow squash merging only, so the PR title is the commit message. Optionally add `image` (ci).

A failing `security` check means a new advisory landed, which can happen without any change in the PR. Fix it with the Dependabot security PR, or run `go get` / `npm audit fix` on a branch, and rebase the others. Only if there is no fix available, record why and merge with an admin override.

## Running the scans locally

```sh
go run golang.org/x/vuln/cmd/govulncheck@v1.10.0 ./...   # use the pinned Go (golang:1.27.4 image); an older host toolchain reports stdlib findings that are already fixed
(cd web/canvas && npm audit --omit=dev --audit-level=high)
(cd sync && npm audit --omit=dev --audit-level=high)
docker run --rm -v "$PWD":/repo -w /repo rhysd/actionlint:latest   # workflow lint
```
