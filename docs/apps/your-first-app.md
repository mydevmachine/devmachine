# Make your first app

This puts a web page in the macOS app's sidebar, then changes it and takes
it away. It takes two minutes and one command each step. You need the
`devmachine` CLI and Devmachine for Mac on the same computer.

## 1. Add it

Pick a site you sign in to every day. Here it is a wiki:

```text
$ devmachine apps add wiki --title Wiki --url https://wiki.example.com
added wiki: web https://wiki.example.com
```

That wrote one file, `<config>/apps/wiki.yml`, in your
[configuration folder](../concepts/configuration.md):

```yaml
format: 1
name: wiki
title: Wiki
sidebar: true
order: 0
screen:
  kind: web
  url: https://wiki.example.com
  profile: 1ef43398-b88b-423a-b0a3-472097d9f69c
```

`profile` is where the page keeps its cookies and storage, apart from
every other app. When the configuration folder is a git repository, the
command also commits the file, as `chore(config): add app wiki`.

## 2. Open it

Wiki is now in the sidebar, after the built-in places. Press it and the
page fills the window. Sign in once: the cookies are kept on disk, so the
page is still signed in when you quit the app and open it again.

With no `--icon`, the app draws the site's own favicon, and a tile with
the title's initials until it arrives.

## 3. Check it from a terminal

```text
$ devmachine apps list
wiki  (config)  Wiki
  web https://wiki.example.com  sidebar  order 0  available
```

`config` says it is one of your own. An app with a mistake in its file is
listed as a problem, with the line it is about, and the others still show.

## 4. Change it

`apps edit` writes only the flags you give:

```text
$ devmachine apps edit wiki --icon book --order 5
updated wiki: web https://wiki.example.com
```

`--sidebar=false` takes it off the sidebar and leaves it in the command
palette (⌘K). A new `--url` keeps the profile, so the page stays signed
in.

## 5. Take it away

```text
$ devmachine apps remove wiki
removed wiki
```

The file goes, and the app deletes the page's cookies and storage.

## Next

- A page of widgets in the sidebar instead of a site:
  [a board of widgets](board-apps.md).
- A screen of your own, drawn by the app, fed by a small program:
  [a screen drawn from YAML](views-apps.md).
- Every option of a web app: [a web page that stays logged
  in](web-apps.md).
