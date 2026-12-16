#!/usr/bin/env bash
# The agent on the installer host (./sk8s.sh update-agent) and the machine
# work the console asks of it, against a fake kubectl and ansible-playbook:
# a new node template, replacing control-plane nodes from the NodeReplacement
# queue, and fetching the installer state from the cluster.
set -euo pipefail
repo=$(cd "$(dirname "$0")/.." && pwd)
t=$(mktemp -d)
trap '[ -n "${KEEP:-}" ] || rm -rf "${t:?}"' EXIT
w="$t/repo"
mkdir -p "$w/group_vars/all" "$w/.work/state/demo/pki" "$w/.work/state/demo/ssh" "$w/.work/bundle/bin" "$t/bin"
cp "$repo/sk8s.sh" "$w/"
echo 'cluster_name: demo' > "$w/group_vars/all/cluster.yml"
touch "$w/.work/state/demo/kubeconfig"
echo "host key" > "$w/.work/state/demo/ssh/id_ed25519"
echo "old ca" > "$w/.work/state/demo/pki/ca.crt"
cat > "$w/.work/bundle/manifest.json" <<'EOF'
{"bundle_version": "2026.12.20-abc", "versions": {"kubernetes": "v1.37.5", "sovereign-k8s": "v0.3.0"},
 "provenance": {"country": "NL", "built_at": "2026-12-20T10:00:00Z"},
 "node_os": {"default": "debian-13", "available": {"ubuntu-24.04": {"name": "Ubuntu 24.04 LTS (noble)"}, "debian-13": {"name": "Debian 13 (trixie)"}}}}
EOF
# kubectl: answers from files in $t; status patches are applied to the queue.
cat > "$w/.work/bundle/bin/kubectl" <<EOF
#!/usr/bin/env bash
a="\$*"
case "\$a" in
  *"configmap sk8s-release"*) cat "$t/current" ;;
  *"desiredUpdate"*) ;;
  *"desiredTemplate.requestedTime"*) cat "$t/tplreq" ;;
  *"desiredTemplate.nodeOS"*) cat "$t/tplos" ;;
  *"get deployment sk8s-updater"*) [ -f "$t/incluster" ] ;;
  *"get secret sk8s-installer-state"*) [ ! -f "$t/state.b64" ] || cat "$t/state.b64" ;;
  *"get nodereplacements.sk8s.io -o json"*) cat "$t/reps.json" ;;
  *"patch nodereplacements.sk8s.io"*) python3 "$t/patch.py" "\$5" "\${@: -1}" ;;
  *"create configmap"*) printf '%s\n' "\$@" ;;
  *"apply --server-side"*) c=\$(cat); if grep -q sk8s-installer-agent <<< "\$c"; then echo "\$c" > "$t/published"; else echo "\$c" > "$t/published-update"; fi ;;
  *"get nodes"*) ;;
  *) echo "unexpected kubectl \$a" >&2; exit 1 ;;
esac
EOF
cat > "$t/patch.py" <<EOF
import json, sys
name, patch = sys.argv[1], json.loads(sys.argv[2])
q = json.load(open("$t/reps.json"))
for r in q["items"]:
    if r["metadata"]["name"] == name:
        r.setdefault("status", {}).update(patch["status"])
json.dump(q, open("$t/reps.json", "w"))
open("$t/patches", "a").write(name + " " + patch["status"]["phase"] + " " + patch["status"].get("message", "") + "\n")
EOF
# ansible-playbook: records how it was called; the plan play writes the plan.
cat > "$t/bin/ansible-playbook" <<EOF
#!/usr/bin/env bash
echo "\$*" >> "$t/ansible"
case "\$*" in
  *replace-plan*) mkdir -p .work; sed -E 's/.*sk8s_replace=//' <<< "\$*" > .work/replace-plan; exit 0 ;;
esac
echo "PLAY [Replace a node - destroy the old machine, make a new one from the template] ***"
echo "TASK [kubeadm : Run kubeadm join (control plane)] ******"
sleep 1
if [ -f "$t/fail" ]; then echo "fatal: [lab-cp-2]: FAILED! => etcd member is not healthy"; exit 2; fi
EOF
chmod +x "$w/.work/bundle/bin/kubectl" "$t/bin/ansible-playbook"
export PATH="$t/bin:$PATH" SK8S_UA_POLL=1
pub() { grep -A1 -- "--from-literal=$1=" "$t/published" | head -1 | sed -E "s/^--from-literal=$1=//"; }
agent() { "$w/sk8s.sh" update-agent once > /dev/null; }
fail() { echo "FAIL: $*" >&2; [ ! -f "$t/published" ] || cat "$t/published" >&2; exit 1; }
check() { [ "$(pub "$1")" = "$2" ] || fail "$1 is '$(pub "$1")', want '$2'"; echo "ok: $1 = $2"; }
ran() { grep -c -- "$1" "$t/ansible" 2>/dev/null || true; }
queue() { # name:node:executor:phase ... oldest first
  python3 - "$@" > "$t/reps.json" <<'PY'
import json, sys
items = []
for i, spec in enumerate(sys.argv[1:]):
    name, node, ex, phase = spec.split(":")
    r = {"metadata": {"name": name, "creationTimestamp": f"2026-12-01T10:{i:02d}:00Z"}, "spec": {"nodeName": node}}
    if ex or phase:
        r["status"] = {k: v for k, v in (("executor", ex), ("phase", phase)) if v}
    items.append(r)
print(json.dumps({"items": items[::-1]}))  # the API gives no order
PY
}
phase() { python3 -c 'import json,sys; print(next(r for r in json.load(open(sys.argv[1]))["items"] if r["metadata"]["name"]==sys.argv[2]).get("status",{}).get("phase",""))' "$t/reps.json" "$1"; }
message() { python3 -c 'import json,sys; print(next(r for r in json.load(open(sys.argv[1]))["items"] if r["metadata"]["name"]==sys.argv[2]).get("status",{}).get("message",""))' "$t/reps.json" "$1"; }

echo "2026.12.20-abc" > "$t/current"; : > "$t/tplreq"; : > "$t/tplos"; : > "$t/ansible"; queue
touch "$t/incluster"   # sk8s-updater does the updates; the machine work is still this agent's

# ---- nothing asked: a heartbeat, nothing runs
agent
check bundle 2026.12.20-abc
[ -n "$(pub heartbeat)" ] || fail "no heartbeat"
[ ! -s "$t/ansible" ] || fail "ansible ran without a request"
[ ! -f "$t/published-update" ] || fail "the agent took over the updates from sk8s-updater"
echo "ok: with sk8s-updater in the cluster the agent only does the machine work"

# ---- node template
echo "2026.12.13-old" > "$t/current"; echo "t1" > "$t/tplreq"
agent
check templateState Failed
grep -q "the cluster runs 2026.12.13-old" "$t/published" || fail "no reason for refusing the template"
[ ! -s "$t/ansible" ] || fail "built a template from a bundle the cluster does not run"
echo "ok: no template from a bundle that is not what the cluster runs"

echo "2026.12.20-abc" > "$t/current"; echo "t2" > "$t/tplreq"
agent
check templateState Completed
check templateBundle 2026.12.20-abc
check templateRequest t2
[ "$(ran 'site.yml --tags template -e sk8s_rebuild_template=true')" = 1 ] || fail "rebuild-template did not run once: $(cat "$t/ansible")"
agent
[ "$(ran 'tags template')" = 1 ] || fail "the template was built again without being asked"
echo "ok: the template is built once per request"

echo "t3" > "$t/tplreq"; touch "$t/fail"
agent
check templateState Failed
grep -q "etcd member is not healthy" "$t/published" || fail "no error message for the template"
rm "$t/fail"
agent
check templateState Failed
echo "ok: a failed template build is reported and not retried by itself"

# ---- another operating system for the nodes
check nodeOS debian-13
check nodeOSAvailable "debian-13=Debian 13 (trixie);ubuntu-24.04=Ubuntu 24.04 LTS (noble)"
echo "t3a" > "$t/tplreq"; echo "ubuntu-26.04" > "$t/tplos"; n=$(ran 'tags template')
agent
check templateState Failed
grep -q "does not carry node OS ubuntu-26.04 (it has: debian-13 ubuntu-24.04)" "$t/published" || fail "no reason for refusing the node OS"
[ "$(ran 'tags template')" = "$n" ] || fail "built a template for a node OS the bundle does not carry"
[ ! -e "$w/.work/state/demo/node-os" ] || fail "kept a node OS the bundle does not carry"
check nodeOS debian-13
echo "t3b" > "$t/tplreq"; echo "ubuntu-24.04" > "$t/tplos"
agent
check templateState Completed
check templateNodeOS ubuntu-24.04
check nodeOS ubuntu-24.04
[ "$(cat "$w/.work/state/demo/node-os")" = ubuntu-24.04 ] || fail "the choice is not in the installer state"
[ "$(stat -c %a "$w/.work/state/demo/node-os")" = 600 ] || fail "the choice is not 0600"
echo "t3c" > "$t/tplreq"; : > "$t/tplos"   # no OS named: the choice stays
agent
check nodeOS ubuntu-24.04
check templateNodeOS ubuntu-24.04
echo "ok: the node OS changes only to one the bundle carries, and stays chosen"
# The same from the command line.
marked() { local want=$1 out; shift; out=$("$w/sk8s.sh" node-os "$@"); grep -q "^\* $want" <<< "$out"; }
marked ubuntu-24.04 || fail "node-os does not mark the choice"
if "$w/sk8s.sh" node-os 'fedora-42; touch /tmp/sk8s-evil' >/dev/null 2>&1; then fail "node-os accepted an unknown OS"; fi
[ "$(cat "$w/.work/state/demo/node-os")" = ubuntu-24.04 ] || fail "a refused node OS changed the choice"
marked debian-13 debian-13 || fail "node-os debian-13"
echo 'node_os: "ubuntu-24.04"' >> "$w/group_vars/all/cluster.yml"
marked debian-13 || fail "the installer state should win over cluster.yml"
marked ubuntu-24.04 reset || fail "after reset cluster.yml decides"
sed -i '/^node_os:/d' "$w/group_vars/all/cluster.yml"
marked debian-13 || fail "without a choice the bundle's default"
echo "ok: ./sk8s.sh node-os shows, sets and resets the choice"

# ---- installer state from the cluster
mkstate() { python3 - "$t/state.b64" "$@" <<'PY'
import base64, io, sys, tarfile
out, members = sys.argv[1], sys.argv[2:]
buf = io.BytesIO()
with tarfile.open(fileobj=buf, mode="w:gz") as tf:
    for m in members:
        kind, name = m.split("=", 1)
        ti = tarfile.TarInfo(name)
        if kind == "link":
            ti.type, ti.linkname = tarfile.SYMTYPE, "/etc/passwd"
            tf.addfile(ti)
        else:
            data = b"from the cluster\n"
            ti.size = len(data)
            tf.addfile(ti, io.BytesIO(data))
open(out, "w").write(base64.b64encode(buf.getvalue()).decode())
PY
}
mkstate file=./pki/ca.crt file=./secrets/encryption.key
grep -q "2 files" < <("$w/sk8s.sh" state-pull) || fail "state-pull did not report 2 files"
[ "$(cat "$w/.work/state/demo/pki/ca.crt")" = "from the cluster" ] || fail "the state was not updated"
[ "$(stat -c %a "$w/.work/state/demo/secrets/encryption.key")" = 600 ] || fail "a state file is not 0600"
[ "$(cat "$w/.work/state/demo/ssh/id_ed25519")" = "host key" ] || fail "the SSH key was touched"
echo "ok: state-pull brings the installer state from the cluster"
for bad in "file=../../evil" "file=/tmp/sk8s-evil" "file=ssh/id_ed25519" "file=kubeconfig" "link=pki/link"; do
  echo "old ca" > "$w/.work/state/demo/pki/ca.crt"
  mkstate "$bad" file=./pki/ca.crt
  if "$w/sk8s.sh" state-pull >/dev/null 2>&1; then fail "state-pull accepted $bad"; fi
  [ ! -e "$t/evil" ] && [ ! -e /tmp/sk8s-evil ] && [ ! -L "$w/.work/state/demo/pki/link" ] || fail "$bad was written"
  [ "$(cat "$w/.work/state/demo/ssh/id_ed25519")" = "host key" ] || fail "$bad replaced the SSH key"
done
echo "ok: state-pull refuses paths outside the state directory, the SSH key, the kubeconfig and links"
# A state the agent cannot use stops the machine work.
echo "t4" > "$t/tplreq"
agent
check templateState Failed
grep -q "Could not fetch the installer state" "$t/published" || fail "a bad installer state did not stop the template build"
mkstate file=./pki/ca.crt
echo "ok: machine work stops when the installer state cannot be fetched"

# ---- replacing control-plane nodes
: > "$t/ansible"; : > "$t/patches"
# Not this host's turn: a worker is first (the autoscaler's), and one nobody looked at yet.
queue r1:lab-worker-1:autoscaler:Draining r2:lab-cp-2:installer:Pending
agent
[ ! -s "$t/ansible" ] || fail "replaced a control-plane node while a worker was away"
queue r0:lab-cp-1:: r2:lab-cp-2:installer:Pending
agent
[ ! -s "$t/ansible" ] || fail "went past a replacement the autoscaler has not looked at"
queue r1:lab-worker-1:autoscaler:Failed r2:lab-cp-2:installer:Pending
agent
[ ! -s "$t/ansible" ] || fail "went past a failed replacement"
echo "ok: one queue - the agent waits for what is ahead of it"

queue r1:lab-worker-1:autoscaler:Done r9:lab-registry::Refused r2:lab-cp-2:installer:Pending r3:lab-cp-3:installer:Pending
agent
[ "$(phase r2)" = Done ] || fail "r2 is $(phase r2): $(message r2)"
[ "$(phase r3)" = Pending ] || fail "more than one node in one step"
[ "$(ran 'tags replace,keepalived,kubernetes -e sk8s_replace_node=lab-cp-2')" = 1 ] || fail "replace-node lab-cp-2 did not run: $(cat "$t/ansible")"
for p in Draining Creating Done; do
  grep -q "^r2 $p" "$t/patches" || fail "no $p reported: $(cat "$t/patches")"
done
agent
[ "$(phase r3)" = Done ] || fail "the next one did not run"
echo "ok: control-plane nodes are replaced one per step, with progress"

queue r2:lab-cp-2:installer:Pending; touch "$t/fail"; : > "$t/ansible"
agent
[ "$(phase r2)" = Failed ] || fail "r2 is $(phase r2)"
grep -q "etcd member is not healthy.*full log on the installer host" < <(message r2) || fail "message: $(message r2)"
rm "$t/fail"; n=$(ran sk8s_replace_node)
agent
[ "$(ran sk8s_replace_node)" = "$n" ] || fail "a failed replacement was retried by itself"
python3 "$t/patch.py" r2 '{"status": {"phase": "Pending"}}'   # Retry in the console
agent
[ "$(phase r2)" = Done ] || fail "retry: r2 is $(phase r2)"
echo "ok: a failed replacement waits for Retry"

queue r2:lab-cp-2:installer:Pending; echo "2026.12.13-old" > "$t/current"; : > "$t/ansible"
agent
[ "$(phase r2)" = Failed ] || fail "wrong bundle: r2 is $(phase r2)"
grep -q "bundle-import" < <(message r2) || fail "wrong bundle: $(message r2)"
[ ! -s "$t/ansible" ] || fail "replaced a node from a bundle the cluster does not run"
echo "2026.12.20-abc" > "$t/current"
echo "ok: no replacement from a bundle that is not what the cluster runs"

# A name that is not a node name never reaches a command line.
python3 - > "$t/reps.json" <<'PY'
import json
print(json.dumps({"items": [{"metadata": {"name": "r1", "creationTimestamp": "2026-12-01T10:00:00Z"},
  "spec": {"nodeName": "lab-cp-1; touch /tmp/sk8s-evil"}, "status": {"executor": "installer", "phase": "Pending"}}]}))
PY
: > "$t/ansible"
agent
[ ! -s "$t/ansible" ] && [ ! -e /tmp/sk8s-evil ] || fail "a bad node name was used"
echo "ok: a bad node name is never run"

# The agent stopped half way: said so, not picked up by itself.
queue r2:lab-cp-2:installer:Creating r3:lab-cp-3:installer:Pending r4:lab-worker-1:autoscaler:Draining
"$w/sk8s.sh" update-agent recover
[ "$(phase r2)" = Failed ] || fail "recover: r2 is $(phase r2)"
grep -q "stopped during the replacement" < <(message r2) || fail "recover: $(message r2)"
[ "$(phase r3)$(phase r4)" = PendingDraining ] || fail "recover touched other replacements"
echo "ok: a replacement the agent was busy with is marked failed when it starts again"
echo "machine agent: all checks passed"
