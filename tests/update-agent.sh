#!/usr/bin/env bash
# The update agent (./sk8s.sh update-agent) against a fake kubectl and a fake
# ansible-playbook: it publishes the imported bundle, refuses a version that
# is not that bundle, runs an update and reports success and failure.
set -euo pipefail
repo=$(cd "$(dirname "$0")/.." && pwd)
t=$(mktemp -d)
trap '[ -n "${KEEP:-}" ] || rm -rf "${t:?}"' EXIT
w="$t/repo"
mkdir -p "$w/group_vars/all" "$w/.work/state/demo" "$w/.work/bundle/bin" "$t/bin"
cp "$repo/sk8s.sh" "$w/"
echo 'cluster_name: demo' > "$w/group_vars/all/cluster.yml"
touch "$w/.work/state/demo/kubeconfig"
cat > "$w/.work/bundle/manifest.json" <<'EOF'
{"bundle_version": "2026.12.20-abc", "versions": {"kubernetes": "v1.37.5", "sovereign-k8s": "v0.3.0"},
 "provenance": {"country": "NL", "built_at": "2026-12-20T10:00:00Z"}}
EOF
# kubectl: answers from files in $t, records what the agent publishes.
cat > "$w/.work/bundle/bin/kubectl" <<EOF
#!/usr/bin/env bash
a="\$*"
case "\$a" in
  *"configmap sk8s-release"*) cat "$t/current" ;;
  *"desiredUpdate.version"*) cat "$t/want" ;;
  *"desiredUpdate.requestedTime"*) cat "$t/req" ;;
  *"get deployment sk8s-updater"*) exit 1 ;;  # no in-cluster updater: the updates are this agent's
  *"desiredTemplate"*|*"get nodereplacements"*) ;;  # nothing asked of the machines (tests/machine-agent.sh)
  *"create configmap sk8s-update"*|*"create configmap sk8s-installer-agent"*) printf '%s\n' "\$@" ;;
  *"apply --server-side"*) c=\$(cat); if grep -q sk8s-installer-agent <<< "\$c"; then echo "\$c" > "$t/published-agent"; else echo "\$c" > "$t/published"; fi ;;
  *"get secrets"*) ;;
  *) echo "unexpected kubectl \$a" >&2; exit 1 ;;
esac
EOF
# ansible-playbook: a short deploy that fails when $t/fail exists.
cat > "$t/bin/ansible-playbook" <<EOF
#!/usr/bin/env bash
echo "TASK [kubeadm : Upgrade the control plane] ******"
sleep 1
if [ -f "$t/fail" ]; then echo "fatal: [cp-1]: FAILED! => kubeadm upgrade failed"; exit 2; fi
echo "2026.12.20-abc" > "$t/current"
EOF
chmod +x "$w/.work/bundle/bin/kubectl" "$t/bin/ansible-playbook"
export PATH="$t/bin:$PATH" SK8S_UA_POLL=1
pub() { grep -A1 -- "--from-literal=$1=" "$t/published" | head -1 | sed -E "s/^--from-literal=$1=//"; }
agent() { "$w/sk8s.sh" update-agent once > /dev/null; }
check() { [ "$(pub "$1")" = "$2" ] || { echo "FAIL: $1 is '$(pub "$1")', want '$2'"; cat "$t/published"; exit 1; }; echo "ok: $1 = $2"; }

echo "2026.12.13-e253cd4" > "$t/current"; : > "$t/want"; : > "$t/req"
agent
check available 2026.12.20-abc
check availableKubernetes v1.37.5
check state Idle

# A version that is not the imported bundle is refused.
echo "2099.01.01" > "$t/want"; echo "t1" > "$t/req"
agent
check state Failed
grep -q "not 2099.01.01" "$t/published" || { echo "FAIL: no reason given"; exit 1; }
echo "ok: refuses a bundle that is not imported"

# The imported bundle: the update runs and completes.
echo "2026.12.20-abc" > "$t/want"; echo "t2" > "$t/req"
agent
check state Completed
check target 2026.12.20-abc
[ "$(cat "$t/current")" = 2026.12.20-abc ] || { echo "FAIL: deploy did not run"; exit 1; }

# Done: asking again for the running version does nothing.
agent
check state Completed

# A failing deploy is reported, and not retried until asked again.
echo "2026.12.13-e253cd4" > "$t/current"; echo "t3" > "$t/req"; touch "$t/fail"
agent
check state Failed
grep -q "kubeadm upgrade failed" "$t/published" || { echo "FAIL: no error message"; exit 1; }
rm "$t/fail"
agent
check state Failed
echo "ok: a failed update is not retried by itself"
echo "t4" > "$t/req"
agent
check state Completed
echo "update agent: all checks passed"
