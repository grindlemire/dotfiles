# dots

`dots` sets up a machine from two chezmoi sources, this public repo and a
private one, and keeps it in step: `dots init` once, then `dots update`. It never
overwrites a file it didn't put there. `CONTRACT.md` describes what it expects
from the repos.

## Install

### macOS and Linux with Homebrew

```sh
brew install grindlemire/tap/dots
```

### Arch Linux

```sh
yay -S dots-bin       # or paru, or any AUR helper
```

### Other Linux

Download the archive for your machine from the
[releases](https://github.com/grindlemire/dotfiles/releases) (tags
`dot/vX.Y.Z`), verify it as below, and put `dots` on your `PATH`.

### From source

```sh
go install github.com/grindlemire/dotfiles/dot/cmd/dots@latest
```

This build reports its version as `dev`.

## A machine that already has a git or ssh config

`dots apply` never replaces a file it didn't write; it skips it and says so.
For `~/.config/git/config` and `~/.ssh/config` that leaves the setup half
done, because the managed file is what includes the others dots adds. To keep
your settings and still switch to the managed file:

```sh
dots adopt --dry-run ~/.config/git/config ~/.ssh/config   # see what it does
dots adopt ~/.config/git/config ~/.ssh/config
```

Your file's contents move to `~/.config/git/local.gitconfig` or
`~/.ssh/config.d/00-local.conf`, which the managed config includes so that
your settings still win (except over a per-org git identity from the private
repo's `orgs.gitconfig`, which loads after it), and a copy stays at
`<path>.before-dots`. `dots init`
offers this for each such file (default no). `dots apply --force <path>`
instead replaces a file outright.

## The name

The program is `dots` because graphviz already installs a `dot` binary (Go's
pprof calls it to draw graphs) and Homebrew has an unrelated `dot` cask. The
Go module and this folder keep the name `dot`, and release tags stay
`dot/vX.Y.Z`.

## Verifying downloads

Each release has `checksums.txt` (SHA-256 of every archive) and
`checksums.txt.minisig`, a [minisign](https://jedisct1.github.io/minisign/)
signature of it. The public key:

```
TODO-MINISIGN-PUBLIC-KEY
```

```sh
v=1.2.3 os=linux arch=amd64     # arch: amd64 or arm64; os: linux or darwin
base="https://github.com/grindlemire/dotfiles/releases/download/dot%2Fv$v"
curl -fsSLO "$base/dots_${v}_${os}_${arch}.tar.gz"
curl -fsSLO "$base/checksums.txt"
curl -fsSLO "$base/checksums.txt.minisig"

minisign -Vm checksums.txt -P 'TODO-MINISIGN-PUBLIC-KEY'
sha256sum --ignore-missing -c checksums.txt     # macOS: shasum -a 256 --ignore-missing -c

tar -xzf "dots_${v}_${os}_${arch}.tar.gz" dots
install -m 755 dots ~/.local/bin/dots
```

`minisign -V` prints a trusted comment, `dots <version> checksums.txt`. Check
that it names the version you asked for: the comment is signed, so it stops an
old, validly signed release from being passed off as a new one.

## Releasing

Releases come only from tags on the public repo. Push a tag to GitStack; the
mirror carries it to GitHub, where the `release` job in
`.github/workflows/dot.yml` runs goreleaser:

```sh
git tag dot/v1.2.3
git push origin dot/v1.2.3
```

Tags are `dot/vX.Y.Z` because `dot/` is its own Go module; that's also what
makes `go install ...@v1.2.3` work. A tag with a pre-release suffix
(`dot/v1.2.3-rc.1`) makes a GitHub pre-release and skips the Homebrew and AUR
updates.

One release builds `darwin` and `linux` for `amd64` and `arm64` with
`CGO_ENABLED=0` and `-X main.version=<version>`, and publishes:

- a GitHub release on `github.com/grindlemire/dotfiles` with the archives,
  `checksums.txt` and `checksums.txt.minisig`;
- `Formula/dots.rb` in `grindlemire/homebrew-tap`;
- the AUR package `dots-bin`.

goreleaser OSS can't strip the `dot/` prefix, so the job makes a local
`vX.Y.Z` tag for goreleaser and creates the GitHub release itself on the real
tag. `.goreleaser.yaml` explains the details. The formula and PKGBUILD are
pushed a few seconds before the release assets are uploaded; an install in that
window fails with a 404 and works on retry.

### Repository secrets (GitHub, on grindlemire/dotfiles)

| Secret | What |
|---|---|
| `HOMEBREW_TAP_TOKEN` | fine-grained token with Contents: read and write on `grindlemire/homebrew-tap` only |
| `AUR_KEY` | private SSH key (no passphrase) whose public half is on the AUR account that owns `dots-bin` |
| `MINISIGN_KEY` | the contents of the minisign secret key file |
| `MINISIGN_PASSWORD` | that key's password |

The release itself uses the job's own `GITHUB_TOKEN`.

### Trying a release locally

From a clone (not a worktree you care about), with goreleaser and minisign
installed:

```sh
minisign -G -p /tmp/test.pub -s /tmp/test.key          # a throwaway key
export MINISIGN_KEY_FILE=/tmp/test.key MINISIGN_PASSWORD=<its password>
export HOMEBREW_TAP_TOKEN=unused AUR_KEY=unused
goreleaser check
goreleaser release --snapshot --clean
```

`dist/` then holds the archives, the signed checksums, `homebrew/Formula/dots.rb`
and `aur/dots-bin.pkgbuild`. Don't commit `dist/`.
