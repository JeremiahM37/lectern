# Profiles: several Lectern servers from one terminal

A profile saves a Lectern server you use often under a name, such as `home`,
`work` or `team`. Then `lectern --home` opens that server's dashboard, and
`lectern --home COMMAND` runs any client command against it. Plain `lectern`
keeps using the server it always did (see
[Which server](terminal-client.md#which-server)).

```sh
lectern profile add home --api http://homeserver:9110 --attach-host homeserver
lectern --home                      # the home server's dashboard
lectern --home attach session 12    # attach to one of its sessions
lectern --home api GET /sessions    # any client command
lectern                             # unchanged: your usual server
```

`lectern --profile home` and `LECTERN_PROFILE=home lectern` do the same as
`lectern --home`. The dashboard's title shows the profile name, for example
`◆ Lectern · home`, so you can tell which server you're looking at.

## What a profile sets

A profile sets the variables that already decide where a client command goes,
for that one command and everything it starts:

| Profile field | Sets | Left out |
|---|---|---|
| `api` (required) | `LECTERN_API` | — |
| `token` or `token_file` | `LECTERN_AUTH_TOKEN` | cleared |
| `attach_host` | `LECTERN_ATTACH_HOST`, the SSH alias attach uses for sessions on that server | cleared |
| `proxy` | `HTTP_PROXY` and `HTTPS_PROXY` (both cases) | your own proxy settings are kept |
| `env` | any other variable; `null` clears one | — |

A token or SSH alias the profile leaves out is **cleared**, not inherited from
your shell. Your usual server's token and alias never reach another server.

Attaching to a session on a remote server runs
`ssh -tt ATTACH_HOST … lectern --hosted-attach …`, so `attach_host` must be an
SSH alias that reaches the server as the user Lectern runs as. Without one,
the dashboard and every API command still work, but attaching says to set it.

## Servers behind a proxy

When the server is only reachable through a proxy, give it to the profile.
For example, a second Tailscale network can run in userspace mode with a
SOCKS5 port:

```sh
tailscaled --tun=userspace-networking --socks5-server=127.0.0.1:1055 ...
lectern profile add lab --api http://100.64.0.7:9110 \
  --proxy socks5://127.0.0.1:1055 --attach-host lab
```

The proxy covers the dashboard, its live preview, files and the API. Attach
goes over SSH, so give the SSH alias its own route, for example
`ProxyCommand tailscale --socket=… nc %h %p` in `~/.ssh/config`.

## Keeping servers apart

`--env` and `--unset` set or clear other variables for one server's commands.
For example, this keeps a memory server meant for one Lectern away from another:

```sh
lectern profile add home --api http://homeserver:9110 --attach-host homeserver \
  --unset LECTERN_GRIMOIRE_URL --unset LECTERN_GRIMOIRE_CONTEXT_MODE
```

## The profiles file

`lectern profile list` shows every profile and the file's path:
`profiles.json` in Lectern's config folder (`~/.config/lectern` on Linux,
`~/Library/Application Support/lectern` on macOS, `%AppData%\lectern` on
Windows). Set `LECTERN_PROFILES` to use another file. It is written with
mode 0600, since a profile can hold a token; `token_file` keeps the token
in a file of its own instead.

```json
{
  "profiles": {
    "home": {
      "api": "http://homeserver:9110",
      "attach_host": "homeserver",
      "env": { "LECTERN_GRIMOIRE_URL": null }
    },
    "lab": {
      "api": "http://100.64.0.7:9110",
      "proxy": "socks5://127.0.0.1:1055",
      "token_file": "~/.config/lectern/lab.token"
    }
  }
}
```

Profile names use letters, digits, `-` and `_`. Names that are lectern's own
flags (`help`, `version`, `profile`, anything starting with `local`) are
refused, so `--NAME` can never shadow one. A profile flag comes first:
`lectern --home claude`, not `lectern claude --home`.

## Which commands use a profile

Every client command does: the dashboard, `attach`, `api`, `restore`, `shell`,
`files`, `doctor` and the rest. Commands that run or manage a server on this
machine, such as `serve`, `local`, `relay`, `update` and `backup`, never do. An
explicit `--NAME` on one of them is an error, and `LECTERN_PROFILE` is
ignored there. `lectern doctor` prints the active profile on its `profile` line.

Inside a Lectern session, `LECTERN_PROFILE` from the environment is ignored,
so an agent's own `lectern post`, `lectern mcp` and the rest stay on the board
that launched it. A `--NAME` typed there still works. Your private local
runtime never passes `LECTERN_PROFILE` on to its agents.

`lectern --home claude` starts a session for the current folder's path, which
only makes sense when the server can see this machine's files. For a server
elsewhere, start sessions from its dashboard (`n`).
