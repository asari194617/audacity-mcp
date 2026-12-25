#!/bin/bash
set -euo pipefail

directory="$1"
mkdir -p "$directory"
cat > "$directory/blocked-command" <<'SH'
#!/bin/sh
directory=${0%/*}
command=${0##*/}
printf '%s\n' "$command" >> "$directory/invocations"
printf 'Unexpected Python tool in CI: %s\n' "$command" >&2
exit 127
SH
chmod +x "$directory/blocked-command"

for command in python python2 python3 pip pip2 pip3 pipx aqt aqtinstall python3.{8..15} pip3.{8..15}; do
    ln -s blocked-command "$directory/$command"
done

printf '%s\n' "$directory"
