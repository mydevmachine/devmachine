# Connectors

Connectors is one place for the accounts your agents use. You connect a
service once, on one machine of your tailnet. Every agent, on any machine,
then reaches it through that machine, without signing in again.

The `connectors` package sets it up. `devmachine connectors` and the
Connectors place in the app are two ways to use it; both call the same API.

## Connections and groups

A **connection** is one account on one service: a Linear workspace, a GitHub
token, an API of your own. It comes from the catalog the package ships, or
you add it by address: an MCP server, or an API described by an OpenAPI
document.

A **group** is a set of connections with an MCP address and keys of its own.
An agent connects to a group, never to a connection. So `work` can hold your
company's Linear and GitHub, `personal` your own, and an agent given a key of
`work` cannot see the other.

For each connection in a group you choose its tools: all of them, the
read-only ones, or the ones you name.

A group can also hold **everything**: `groups create everything --all`. It
has every connection, takes each new one by itself, and is the answer to "one
MCP with all my accounts". It is not made for you. An address that opens
every account you connect, now and later, is something you ask for.

## Why it needs Tailscale

Nothing listens on a public address. The service answers on loopback, and
`tailscale serve` publishes it over HTTPS inside your tailnet, on the
machine's `ts.net` name with its real certificate.

That one decision does three jobs. Only your devices reach it. A group's MCP
address works from any of them. And a service you sign in to can send your
browser back to an HTTPS address, which providers insist on: they refuse
plain HTTP everywhere but loopback.

So the machine has to be in your tailnet, and so does every client. A sync
of the package stops before installing anything when Tailscale is missing or
not logged in, and says which.

## Why the CLI goes over SSH

`devmachine connectors` does not call the tailnet address. It reaches the
machine over SSH, as `devmachine run` does, and calls the API there, on
loopback.

- It works from a computer that is not in the tailnet.
- The admin token never leaves the machine. Your keychain holds it only to
  deliver it.
- It is the same path `devmachine remote` and `devmachine scheduled` use, so
  it fails and is fixed the same way.

A value you type, such as a client secret, travels on the command's input,
never as one of its words: a word is in `ps` for every account on the machine
while the command runs.

## Three kinds of secret, three doors

| Door | Opens with | Who holds it |
| --- | --- | --- |
| The admin API | the admin token | the machine; your keychain delivers it |
| The screen | a sign-in code, then a session | made by `devmachine connectors open`, good once, for five minutes |
| A group's MCP address | a key of that group | the agent you gave it to |

Being in the tailnet opens none of them. A key opens one group. The admin
token does not open a group's address, and a key does not open the API.

No secret is ever read back. A token or a client secret you store is kept
encrypted on the machine, and a key is shown once, when it is made.

## Where the app's Connectors place gets its address

The address is the machine's `ts.net` name, which differs for every person,
so the package cannot write it in its app. Its app says `url_setting:
base_url` instead: the address is read from the `connectors.base_url` setting
of the machine that has the package.

`devmachine connectors open` writes that setting the first time it runs. The
package builds the same address when the setting is empty, so writing it
changes nothing on the machine. Until then `devmachine apps list` shows the
app as unavailable, with the reason.

## The engine can be replaced

The package runs [comind-mcp](https://github.com/comind-pro/comind-mcp)
behind its own API. The CLI and the screen never speak to the engine, and its
address is never published. If another engine serves better one day, the
package changes and nothing here does.
