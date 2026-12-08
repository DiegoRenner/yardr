# Arch packaging

Two packages for the AUR, each a directory with a `PKGBUILD`:

- `yardr-bin/`: the signed Linux release from yardr.dev, installed as it is.
- `yardr-git/`: built from the newest commit on GitHub, as `contrib/release/build`
  builds a release (static, `-trimpath`, stripped, stamped with the version).

## Install here

In either directory:

    makepkg -si

## What is installed

`/usr/bin/yardr`, its bash, zsh and fish completions (`yardr completion`), and
the README and licence files. Left out on purpose:

- `server-yard`, the other program a release archive holds. It sets a yard up
  on a fresh server: it writes systemd user units and turns on linger in one
  user's home (docs/install.md, "On a server"). That is an operator's one-time
  run, not something a system package puts in `/usr/bin`; take it from the
  archive or a checkout.
- Any system unit or polkit file: yardr has none. Its login services are the
  user's own (`yardr daemon install`, `yardr web install`).
- docs: they are in the binary (`yardr docs`).

yardr also needs [herdr](https://herdr.dev) and an agent harness (claude, codex,
...) on `PATH`. Neither is in the Arch repositories, so the packages depend on
`git` alone; `yardr doctor` says what is still missing.

## Upgrading

Upgrade through pacman (or an AUR helper), not `yardr upgrade`. That command
writes the new build over the binary it runs from
([docs/upgrade.md](../../docs/upgrade.md#where-it-writes)): as a user it fails
at once on the unwritable `/usr/bin`, and as root it would replace a file
pacman owns, which pacman then reports as altered. A pacman upgrade replaces
`/usr/bin/yardr` and needs nothing more from you: the server and daemon watch
the file they run from and restart themselves on the new build, as they do
after any upgrade ([docs/configuration.md](../../docs/configuration.md#upgrading)).

Coming from `install.sh`: its `~/.local/bin/yardr` comes before `/usr/bin` on
most `PATH`s, and the login services name the binary they were installed with.
Remove `~/.local/bin/yardr`, then run `yardr down --login` and `yardr up
--login` once more, so that the services are written again for
`/usr/bin/yardr` (`up --login` alone leaves a service it finds as it is).

## Versions

`yardr-bin` pins a release and its checksums. `./update` reads
`https://yardr.dev/releases/latest.json`, checks it against that release's
`checksums.txt`, verifies the minisign signature of that `checksums.txt`
against the release key (it refuses without a good one, and needs `minisign`
installed), rewrites `pkgver`, the checksums and `.SRCINFO`, and does nothing
when already current. Check the result with `makepkg -si`.

`yardr-git` needs no bump: `pkgver()` reads `git describe` at build time, so
any commit gives a new version. Its `.SRCINFO` carries the version of the last
build and may lag; the AUR only needs the files to be valid. Its `check()` runs
`go test ./...`, as CI's plain run does, with nothing skipped (`makepkg
--nocheck` skips it; what it needs of the build environment is in the
`PKGBUILD`). Three of those tests assume
the machine has no herdr or claude in `/usr/bin` and fail where it has: build
on such a machine in a clean chroot (`extra-x86_64-build` from `devtools`, or
`makechrootpkg`).

## Publishing

`.github/workflows/aur.yml` runs on a `v*` tag (prereleases, with a `-`, are
skipped) and by hand. On a tag it waits for `latest.json` to name that tag,
about ten minutes at most; run it by hand once the release is published
(docs/install.md, "Making a release") if that was missed. It runs
`yardr-bin/update`, checks the checksums (`makepkg --verifysource`) and that
`makepkg --printsrcinfo` equals `.SRCINFO`, then pushes both packages to the AUR
if their files differ from the AUR's. It refuses to push a `yardr-bin` older
than the AUR's: an older release is signed too, so a `latest.json` that names
one would pass `update`.

The workflow does not commit the bumped `PKGBUILD` back to this repository: the
AUR's copy is the current one, and `./update` in a checkout brings this one up.

### AUR setup

For whoever holds the AUR account: add the account's SSH key to the AUR, and
the private half as the secret `AUR_SSH_PRIVATE_KEY` of a GitHub environment
named `aur` (not a repository secret), whose deployment branches and tags are
limited to `main` and `v*`: the job runs in that environment, so the key
reaches no other ref by name. That limit is by the ref's name alone, and a `v*`
tag can point at any commit, whose own workflow file the run then uses, so turn
on "Required reviewers" for the environment before the key goes in: every AUR
publish then waits for a maintainer's approval before the key is released. (A
tag ruleset limiting who may create `v*` tags is the weaker alternative.) The
workflow's own ref check is only an accident guard. Without the secret the
workflow validates and ends green without pushing. The AUR's host keys are
`aur_known_hosts`, checked against the fingerprints on
https://aur.archlinux.org; the push trusts no others.

`test-aur.sh` runs the workflow's push step, as written, against local
repositories in place of the AUR's: it pushes over an older version and into a
new package, and checks that a newer AUR version is refused and left alone.
It needs `vercmp` (pacman) and skips without it.

A package not yet on the AUR needs nothing by hand: the workflow's clone of a
new name is an empty repository, and its first push creates the package.
