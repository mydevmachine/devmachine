# Home has pages

Home in the app can be more than one page, like desktops on a computer: a
row of dots under it, and a sideways swipe to turn the page.

## Where a page lives

- The first page is `<config>/boards/home.yml`, as it always was.
- Every other page is a file in `<config>/boards/home/`. The file name is
  the page's name: `boards/home/panel.yml` is the page `panel`.
- Every page says `surface: home`. A page is found by its folder, so the
  rule "a board's file is named after its surface" does not apply inside
  `boards/home/`.

The widget contract did not change for this. A page is a Home board in
another file, so everything a Home board can hold, a page can hold.

## What the CLI does

```text
devmachine widgets add devmachine-app/clock --page panel
devmachine widgets set clock --board home --page panel --title Now
devmachine widgets remove clock --page panel
devmachine widgets pages
```

- `add --page` on a page with no file makes the page. It starts empty: the
  default Home board is only for the first page.
- A new page's name is lower case letters, digits and dashes, at most 32,
  and never `home`. A file somebody named differently by hand is still a
  page, and `--page` reaches it by its file name.
- The order of the pages and the page on screen are the app's own state.
  They are not in the config folder, so `widgets pages` lists by name.

## A page in the sidebar

A page can also have a place of its own in the sidebar, as a [board
app](../apps/board-apps.md):

```text
devmachine apps add panel --board
```

It is the same page and the same file: it stays among Home's pages too,
and `widgets add --page panel` fills it. `devmachine apps remove panel`
takes it out of the sidebar and leaves the page.

## What the app does

Only one page runs at a time. A page that is not on screen starts no
command and polls nothing. Deleting a page in the app moves its file to the
Trash.
