# A web page that stays logged in

A web app opens one site in the macOS app and keeps you signed in to it.
Use it for the tools you keep open in a browser all day: the team chat, a
dashboard, an admin page, a service running in one of your workspaces.

```text
devmachine apps add chat --title Chat --url https://chat.example.com --icon bubble.left.and.bubble.right
```

![A web app open in the macOS app: the sidebar with Chat picked, and a team chat page filling the window under back, forward, reload and the address chat.example.com](images/web-app.png)

## Each app has a login of its own

Every web app keeps its cookies, local storage and cache under a profile
of its own, on disk. Nothing is shared with another app, nor with the web
widgets and previews, which keep nothing. That is what keeps you signed in
when the app starts again.

It also means two apps can open the same site as two different people:

```text
devmachine apps add mail-work --title "Work mail" --url https://mail.example.com
devmachine apps add mail-home --title "Home mail" --url https://mail.example.com
```

`apps add` makes the profile and writes it in the file as `profile`.
`apps edit --url` keeps it, so moving an app to a new address does not
sign it out. `apps remove` deletes the file, and the app then deletes the
cookies and storage that no app uses any more.

## The browser's bar

One of your own web apps has back, forward, reload and the address above
the page. A link you follow inside the page stays in the app. To show the
page alone:

```text
devmachine apps edit chat --chrome=false
```

Without the bar, a page that fails to load still offers "Try again", and
a swipe on the trackpad still goes back and forward.

## Icon, title and order

- `--title` is what the sidebar and the command palette call it. Left out,
  it is the name. Keep it short: the sidebar has room for about eight
  characters before it shrinks the text.
- `--icon` is an [SF Symbol](https://developer.apple.com/sf-symbols/)
  name, such as `globe` or `chart.bar`. Left out, the app draws the site's
  favicon, fetched once and kept on disk, and a tile with the title's
  initials until then. `apps edit <name> --icon ""` goes back to that.
- `--order` places it among your apps, lowest first. The apps always come
  after the built-in places.
- `--sidebar=false` keeps it off the sidebar. It still opens from the
  command palette (⌘K).

## A page in one of your workspaces

A web app opens any `http://` or `https://` address the Mac can reach. A
site you published with `devmachine expose`, or a port you reach over
your private network, works the same as a public site. See
[publishing](../concepts/publishing.md).

An address with a user or a password in it is refused: the file may be in
git, and that is no place for a password. Sign in on the page instead.

## The file

```yaml
format: 1
name: chat
title: Chat
summary: The team chat, signed in once.
icon: bubble.left.and.bubble.right
sidebar: true
order: 10
screen:
  kind: web
  url: https://chat.example.com
  profile: 0b9d6a1e-6f0c-4c58-9d5e-2f1a7c3b4d5e
  chrome: false
```

Every key is in [the app format](app-format.md#web).
