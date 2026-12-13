# A root read is a path or one fixed command the lock records whole

#342 let the baremetal plugin read a file as root through exactly `sudo -n cat -- <path>`, and had
`errata.lock` record each such path, so a config change that widens root reads also changes the
lock. #352 adds reads of what a host has loaded rather than what its files say: `nft -j list table
<family> <name>`, `sshd -T` and `auditctl -l`. Each needs root, and none is a file `cat` can read.
So a root read is now one of two things: a path, as before, or one fixed command the plugin
builds, which it runs as `sudo -n <program> <arguments>`.

## The lock records the command as its words

A spec reply's `root` names a command as the program's name and its arguments, joined by single
spaces, such as `nft -j list table inet crowdsec`, and a sudo line of the lock holds those words
after `sudo`: `baremetal sudo nft -j list table inet crowdsec`. A word that starts with `/` is a
path, so a lock of #342 reads as before. A command's program is a bare name and each argument is
of letters, digits and `._/+@-`, so one list of words is the lock's line, the plugin's argument
vector and the end of the sudoers line, and no word holds sudoers syntax.

The lock names the program without its path. Hosts put a program in different places
(`/usr/sbin/nft`, `/sbin/nft`, a Nix store), and the lock is the repository's, not a host's. The
sudoers line, which is per host, names the path: the plugin's gap prints it with the path the host
answered. The lock records reads per plugin, not per host, as it records paths, though the issue
asked for per host: a new host that runs a recorded command is gated by its own sudoers line alone,
which the reference already says for paths.

## The plugin decides that root is needed before it runs anything

These tools fail as an ordinary user, each with a message of its own. The script asks `id -u`
first. As root it runs the command. With `sudo: true` it runs it through `sudo -n`. Otherwise it
runs nothing, and the rule is skipped with the line that grants the command. Reading each tool's
refusal text instead would turn a tool that fails for another reason into a skip. With `sudo`, the
script first asks `sudo -n -l` with the same program and arguments, before anything runs. A no
there is a skip when it exits 1 with nothing on stderr or a message sudo writes for a refusal; any
other failure of it is unknown, so a refusal worded in a way the plugin does not know fails loudly
rather than skipping. Once sudo has said yes, every failure of the command is the command's and
unknown: `sshd -T` echoes the config's paths on stderr, so sudo's words there prove nothing.

The script looks for the program in the system's directories first, the sbin ones among them,
which an ordinary user's `PATH` leaves out on Debian, and then on the user's `PATH`. So a program in
a directory the ssh user may write never takes the place of the system's. That holds only where the
system has the program: on a host whose only `nft` is in `~/.nix-profile/bin`, the user's `PATH`
finds it, and a sudoers line naming that path would hand root to whoever may change it.

## A program run as root must be root's alone

So under `sudo`, and for the sudoers line a skip prints, the script resolves the program's path
with `readlink -f` and requires the program and every directory up to `/` to be owned by root and
writable by neither group nor others. A program that fails is refused: the rule is unknown, the
message names the path that failed and why, and no sudoers line is printed. The resolved path must
also end in the program's name, else a link on the user's `PATH` could pick which of root's
programs the line grants, such as `~/bin/auditctl` to `/usr/bin/bash`. A root ssh user runs
the program it finds without this check, since its `PATH` is root's own. NixOS hosts fail it, since
`/nix/store` is writable by the group `nixbld`; reading them is left for when one is wanted.

A command the lock records has at least one argument, and its program is neither `sudo` nor
`sudoedit`. A sudoers line that names a program without arguments grants it with any arguments, so
a lock line `baremetal sudo nft` would read in review as one command and match a grant of every
use of `nft`.
