#!/usr/bin/env bash
# connection_plugins/sk8s_node.py with real Ansible and a fake kubectl: the
# plugin must run commands, copy (also large) files, template, fetch and use
# become, all through "kubectl exec ... -- nsenter ... --".
set -euo pipefail
repo=$(cd "$(dirname "$0")/.." && pwd)
t=$(mktemp -d)
trap '[ -n "${KEEP:-}" ] || rm -rf "${t:?}"' EXIT
mkdir -p "$t/bin" "$t/node" "$t/out"
# kubectl exec -i -n NS POD -- nsenter ... -- CMD...: check the shape, run CMD.
cat > "$t/bin/kubectl" <<EOF
#!/usr/bin/env bash
[ "\$1 \$2 \$3 \$4" = "exec -i -n sk8s-node-shell" ] || { echo "bad kubectl call: \$*" >&2; exit 9; }
[ "\$5" = "sk8s-node-shell-node1" ] || { echo "wrong pod \$5" >&2; exit 9; }
shift 6
[ "\$1" = nsenter ] || { echo "no nsenter" >&2; exit 9; }
while [ "\$1" != -- ]; do shift; done; shift
echo "\$*" >> "$t/calls"
exec "\$@"
EOF
chmod +x "$t/bin/kubectl"
head -c 3000000 /dev/urandom > "$t/big.bin"
cat > "$t/inv.yml" <<EOF
all:
  hosts:
    node1:
      ansible_connection: sk8s_node
      sk8s_node_pod: sk8s-node-shell-node1
      ansible_python_interpreter: $(command -v python3)
EOF
cat > "$t/play.yml" <<EOF
- hosts: node1
  gather_facts: true
  tasks:
    - ansible.builtin.command: echo hello-from-node
      register: r
      changed_when: false
    - ansible.builtin.assert: {that: ["r.stdout == 'hello-from-node'"]}
    - ansible.builtin.copy: {src: "$t/big.bin", dest: "$t/node/big.bin", mode: "0600"}
    - ansible.builtin.copy: {content: "a: 1\n", dest: "$t/node/small.yml", mode: "0644"}
    - ansible.builtin.template: {src: "$t/tpl.j2", dest: "$t/node/rendered", mode: "0644"}
    - ansible.builtin.fetch: {src: "$t/node/rendered", dest: "$t/out/", flat: true}
    - ansible.builtin.stat: {path: "$t/node/big.bin", checksum_algorithm: sha256}
      register: st
    - ansible.builtin.assert: {that: ["st.stat.checksum == lookup('ansible.builtin.pipe', 'sha256sum $t/big.bin | cut -d\" \" -f1')"]}
EOF
echo 'node={{ inventory_hostname }}' > "$t/tpl.j2"
cd "$repo"
PATH="$t/bin:$PATH" ANSIBLE_CONFIG="$repo/ansible.cfg" ansible-playbook -i "$t/inv.yml" "$t/play.yml" > "$t/log" 2>&1 \
  || { cat "$t/log"; exit 1; }
grep -q 'node=node1' "$t/out/rendered" || { echo "FAIL: fetch/template"; exit 1; }
cmp -s "$t/big.bin" "$t/node/big.bin" || { echo "FAIL: large copy"; exit 1; }
grep -q 'nsenter' "$t/calls" && { echo "FAIL: nsenter reached the command"; exit 1; }
echo "sk8s_node connection: ok ($(wc -l < "$t/calls") kubectl exec calls)"
