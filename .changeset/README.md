# Changesets

A change that users will notice comes with a changeset: run `npx changeset`, pick
patch, minor or major, and write a line or two for the release notes. Commit the file
it makes along with the change.

On `main`, the release workflow keeps a "chore(release): version packages" pull request
open that bumps the version and moves the changesets into CHANGELOG.md. Merging it tags
the release and publishes the builds to GitHub Releases.
