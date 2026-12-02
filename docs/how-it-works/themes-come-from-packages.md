# Themes come from packages

The macOS app ships three looks. Any other look comes from a package: the
pinned packages release, or a package in your configuration folder. There
is no theme store and no folder of loose theme files.

## Why a package

It is the same reason [widgets come from
packages](widgets-come-from-packages.md). A package is already the thing
this project pins, fetches, checks and versions. A theme that rides one
needs no second source to explain, and a team that shares a package of its
own shares its look with it.

It also means your theme works the same way as a published one. A package
of yours with a `themes:` folder is all it takes, and it replaces a
release package of the same name, as packages always do.

## Putting your own theme in

1. Make a package in your configuration folder, or use one you have:
   `<config>/packages/<name>/`, with a `package.yml` and a
   `tasks/main.yml` (an empty list is fine: a package with only themes is
   still an Ansible role).
2. Name the folder in `package.yml`:

   ```yaml
   format: 1
   name: acme-look
   scope: workspace
   summary: The Acme team's look for the app.
   themes: themes
   ```

3. Write the theme at `<config>/packages/acme-look/themes/harbor.yml`.
   [The theme format](../reference/theme-format.md) has a whole one to
   start from.
4. Check it: `devmachine themes validate`. It says what is wrong and on
   which line.
5. `devmachine themes list` now shows `acme-look/harbor`, and so does
   Settings → Appearance → Theme in the app. Pick it there: the app
   changes at once, and Save keeps it.

You do not add the package to a machine or sync anything. A theme changes
only the app on your computer, so nothing has to be installed anywhere.

## The app's own three

The app carries three themes, `app/obsidian` (the default),
`app/daylight` and `app/campfire`. They are files in this same format,
read by the same rules, so a theme you write can do everything they do.
`devmachine themes list` does not list them: they ship with the app, not
with a package. The name `app` is theirs: the app leaves out a theme
from a package called `app`.

This is unlike widgets, where [the app has no built-in
copy](widgets-come-from-packages.md#why-the-app-has-no-built-in-copy). A
widget with no package only leaves a gap on Home. An app with no theme has
no colours to draw anything with, including the screen that says what went
wrong.

## Nothing to approve

A theme is colours and numbers. It runs no command and reads no file, so
the app never asks before using one, whichever package it came from, and
`themes list` shows a package fetched from a git address as `third-party`
without holding it back. What protects you is the format itself: every
value is checked, and a theme whose text would be hard to read is refused.

## When the CLI does not know themes

The app asks the CLI for the list. A CLI from before themes has no
`themes` command; the app then shows its own three and says nothing,
because nothing is wrong. Update the CLI and the packaged themes appear.

An older CLI that meets `themes:` in a `package.yml` ignores it. That
breaks nothing on a machine, so a package with themes needs no
`requires.cli`, unlike one with widgets.

## When a theme goes away

The app remembers the theme you picked by its name. If that theme is no
longer there, because the package was removed, the file was renamed or it
now has a problem, the app draws its default look. It keeps the name, so
the theme comes back by itself when the file does.
