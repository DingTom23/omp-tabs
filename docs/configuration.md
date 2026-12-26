# OMP Tabs settings

[简体中文](configuration.zh-CN.md) · [Back to README](../README.md)

An optional file changes the shortcuts, what reaches your terminal and the Administrator tools. Without it, everything runs on the defaults.

| System | Location |
| --- | --- |
| Windows | `%USERPROFILE%\.omp\agent\omp-tabs.yml` |
| Linux, macOS | `~/.omp/agent/omp-tabs.yml` |

It sits beside OMP's own `keybindings.yml`, so upgrading OMP Tabs never overwrites it. When `PI_CODING_AGENT_DIR` is set, the file is read from that directory. `OMP_TABS_CONFIG` can name a full path instead. The file of the same name beside the launcher is OMP configuration that ships with the program. Leave that one alone.

Restart `omp-tabs` to apply a change. The tab bar shows the line number of a mistake, and all other settings still apply.

## Every setting and its default

Write only the lines you want to change.

```yaml
keys:
  newTab: [Alt+T, Alt+Shift+T, Ctrl+Shift+T]
  closeTab: [Alt+W, Alt+Shift+W]
  recent: Ctrl+Q
  prevTab: [Alt+Left, "Alt+,"]
  nextTab: [Alt+Right, Alt+.]
  sidebar: [Alt+B, Alt+Shift+B]
  jump: Alt
  pageUp: PageUp
  pageDown: PageDown
  bottom: Ctrl+End

appearance:
  motion: subtle
  liveGroup: auto
  outputPreview: 2
  highlightFailures: true

forward:
  title: off
  notify: off
  progress: off
  clipboard: off
  cursor: off

admin:
  mode: off
```

## Motion and command groups

- `motion` defaults to `subtle`, keeping the animated dots and working star. `full` adds a sweep across the text on truecolor terminals. `off` stops OMP Tabs animations. OMP's reduced motion setting takes precedence.
- `liveGroup` opens the latest group automatically with `auto`. Choose `collapsed` to open groups by hand.
- `outputPreview` sets the maximum preview lines per command, from 0 to 8. At 0 you can still open the details.
- `highlightFailures` set to `false` disables red text in failure output. Failure status and counts remain visible.

## Shortcuts

Each entry takes one key, or several in `[ ]`. **Leave it empty to give the key back to OMP.**

```yaml
keys:
  recent: Ctrl+T     # Ctrl+T now returns to the last tab
  prevTab: ""        # Alt+Left is OMP's again and moves by word
  nextTab: ""
```

| Name | Action | What it takes from OMP |
| --- | --- | --- |
| `newTab` | Open a tab | |
| `closeTab` | Close the current tab | |
| `recent` | Switch to the last used tab | Queue a follow-up and approve a tool. Ctrl+Enter also does both in OMP |
| `prevTab`, `nextTab` | Switch to the tab on the left or right | Move by word. Ctrl+Left / Right also does this in OMP |
| `sidebar` | Toggle the sidebar | Move back one word |
| `jump` | Go straight to a tab, together with 1 to 9. Takes modifiers only | |
| `pageUp`, `pageDown` | Page through the transcript or a paged detail | Page through the composer |
| `bottom` | Return from history to the latest output | Taken only while viewing history |

On full-screen pages such as `/model` and `/tree`, **Alt+Left / Right and Alt+B** go to OMP automatically.

Keys are written as in `keybindings.yml`, in any letter case. Modifiers are `Ctrl`, `Alt`, `Shift` and `Super`. Other key names are `Left`, `Right`, `Up`, `Down`, `Home`, `End`, `PageUp`, `PageDown`, `Insert`, `Delete` and `F1` to `F12`. A key that types text needs Ctrl, Alt or Super. Ctrl+C can't be reassigned.

## Terminal forwarding

OMP Tabs draws the screen itself, so by default nothing OMP tells the terminal gets out. Switch on what you need.

| Name | Values | When on |
| --- | --- | --- |
| `title` | `on` `off` | The window title follows the current tab and is restored on exit |
| `notify` | `active` `all` `off` | Forwards the bell and desktop notifications, from the current tab only or from background tabs too |
| `progress` | `on` `off` | Shows progress on the taskbar or terminal tab. Also turn on Native Terminal Progress in OMP's `/settings` |
| `clipboard` | `on` `off` | Lets the current tab copy through the terminal (OSC 52), mostly for SSH. Programs can never read the clipboard |
| `cursor` | `on` `off` | Uses the cursor shape OMP sets, as in Vim mode |

The result depends on what your terminal supports. `notify` sounds alongside the chimes built into OMP Tabs. Set `OMP_TABS_SOUND=off` to silence those. Image protocols can't be forwarded: an image is tied to a place on the screen and would drift as you scroll or switch tabs.

## Administrator commands

Gives each conversation the Administrator tools described in the [README](../README.md#interactive-terminals-and-administrator-commands-windows-and-linux), on Windows and Linux. Off by default. Interactive terminals at your normal privileges don't depend on this setting.

| `mode` | What happens |
| --- | --- |
| `off` | No Administrator tools. Terminals open at your normal privileges only |
| `ask` | Each elevated request waits for Allow, Allow for this conversation or Deny in a dialog, or on Linux in the tab |
| `bypass` | Each elevated request runs without asking. Only the system's own prompt remains when a conversation first elevates: UAC on Windows, the sudo password on Linux |

Restart the launcher after changing the file. Configuration errors, including duplicate Administrator settings, disable the tools in OMP Tabs. Valid shortcuts are preserved.

Use `/admin` for the menu, `/admin status` to inspect this conversation and `/admin revoke` to close its Administrator terminals, keep its other terminals and require confirmation again. Revocation leaves the file and other tabs untouched. New conversations follow the launch configuration.

On Windows, a server started outside OMP Tabs with `omp-tabs admin-mcp` reads `bypass` from this file too, and asks otherwise. `--mode=ask` or `--mode=bypass` after `admin-mcp` overrides the file.

`omp-tabs elevate`, which runs an MCP server such as a desktop automation driver as Administrator, follows the same setting: it refuses to start with `off`, and asks once before starting with `ask`.

## Keyboard support

On Windows, every key reaches OMP in full. Shift+Enter and Ctrl+J both start a new line.

On Linux and macOS, Shift+Enter needs a terminal with the kitty keyboard protocol or xterm's modifyOtherKeys. Other terminals can't tell it from Enter, so use Ctrl+J there.
