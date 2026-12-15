# Contributing

## Commit messages and pull request titles

Releases are made by [release-please](https://github.com/googleapis/release-please), which reads the commit messages on `main` to decide the next version and write the release notes. Pull requests are squash-merged, so a pull request's title becomes its commit on `main`. Write it as a [conventional commit](https://www.conventionalcommits.org/):

```
type(scope): what the change does
```

The scope is optional: the area or command touched, such as `add`, `report` or `release`. Start the description with a lowercase verb and leave off the full stop, for example `fix(add): keep the item's date when moving it`.

| Type | For | Release |
|---|---|---|
| `feat` | a new feature or setting | minor, listed under Features |
| `fix` | a bug fix | patch, listed under Bug Fixes |
| `refactor` | a code change that is neither a fix nor a feature | none |
| `docs` | documentation | none |
| `build` | the build, dependencies | none |
| `test` | adding or changing tests | none |
| `ci` | GitHub Actions and release configuration | none |
| `chore` | anything else | none |

A change that breaks how people use myna gets a `!` after the type or scope, such as `feat(report)!: drop the --csv flag`, and a `BREAKING CHANGE:` paragraph in the pull request description saying what to do instead. While the version is below 1.0.0, it makes a minor release.

Only `feat` and `fix` appear in the release notes, so write their titles for the people who use myna.

A check on each pull request fails when the title doesn't follow this format.

## Branch names

Name a branch `type/short-description`, using the type of its main change, for example `feat/pr-items` or `fix/hours-rounding`. Releases don't depend on it; it just tells you what a branch is for.

## Releases

Don't edit `CHANGELOG.md`, the version in `.claude-plugin/plugin.json` or `.release-please-manifest.json` by hand. release-please keeps a `chore(release): vX.Y.Z` pull request open with those changes; merging it publishes the release.
