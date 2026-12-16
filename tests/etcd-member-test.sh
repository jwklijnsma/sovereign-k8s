#!/usr/bin/env bash
# Tests roles/node_replace/files/sk8s-etcd-member.sh against a fake crictl:
# which member is removed, which members are asked for their health, and what
# happens when one is unhealthy or already gone.
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
script="$here/../roles/node_replace/files/sk8s-etcd-member.sh"
t=$(mktemp -d); trap 'rm -rf "$t"' EXIT
mkdir -p "$t/bin"
cat > "$t/bin/crictl" <<'F'
#!/usr/bin/env bash
# fake: "crictl ps ..." prints a container id; "crictl exec ID etcdctl ..." answers from $FAKE_DIR
if [ "$1" = ps ]; then [ -e "$FAKE_DIR/no-etcd" ] || echo c0ffee; exit 0; fi
shift 3   # exec ID etcdctl
ep=""
for a in "$@"; do case "$a" in --endpoints=*) ep=${a#--endpoints=};; esac; done
args=()
for a in "$@"; do case "$a" in --*) ;; *) args+=("$a");; esac; done
echo "$ep ${args[*]}" >> "$FAKE_DIR/calls"
case "${args[*]}" in
  "member list") cat "$FAKE_DIR/members";;
  "endpoint health") ! grep -qxF "$ep" "$FAKE_DIR/unhealthy" 2>/dev/null;;
  "member remove "*) sed -i "/^${args[2]}, /d" "$FAKE_DIR/members";;
esac
F
chmod +x "$t/bin/crictl"
export PATH="$t/bin:$PATH" FAKE_DIR="$t"
members() {
  cat > "$t/members" <<'F'
1a2b3c4d5e6f7a8b, started, lab-cp-1, https://192.168.1.61:2380, https://192.168.1.61:2379, false
2b3c4d5e6f7a8b9c, started, lab-cp-2, https://192.168.1.62:2380, https://192.168.1.62:2379, false
3c4d5e6f7a8b9c0d, started, lab-cp-3, https://192.168.1.63:2380, https://192.168.1.63:2379, false
F
  : > "$t/calls"; rm -f "$t/unhealthy" "$t/no-etcd"
}
fail() { echo "FAIL $*" >&2; exit 1; }

members
[ "$("$script" started)" = 3 ] || fail "started: want 3"

# health-except: asks the two other members, never the one being replaced
[ "$("$script" health-except lab-cp-2)" = healthy ] || fail "health-except with healthy members"
grep -q "^https://192.168.1.61:2379 endpoint health" "$t/calls" || fail "cp-1 was not asked"
grep -q "^https://192.168.1.63:2379 endpoint health" "$t/calls" || fail "cp-3 was not asked"
! grep -q "^https://192.168.1.62:2379 endpoint health" "$t/calls" || fail "the node being replaced was asked for its health"

# an unhealthy other member stops the replacement
members; echo "https://192.168.1.63:2379" > "$t/unhealthy"
if "$script" health-except lab-cp-2 2>"$t/err"; then fail "an unhealthy member must fail health-except"; fi
grep -q "192.168.1.63" "$t/err" || fail "the error should name the unhealthy member"
# ... but not when it is the node being replaced that is down
[ "$("$script" health-except lab-cp-3)" = healthy ] || fail "the replaced node itself may be down"

# remove: exactly the named member, by its id
members
[ "$("$script" remove lab-cp-2)" = removed ] || fail "remove an existing member"
grep -q "member remove 2b3c4d5e6f7a8b9c$" "$t/calls" || fail "removed the wrong member id: $(cat "$t/calls")"
[ "$(grep -c "member remove" "$t/calls")" = 1 ] || fail "more than one member removed"
[ "$("$script" started)" = 2 ] || fail "two members left"
# again: already gone, nothing is removed
: > "$t/calls"
[ "$("$script" remove lab-cp-2)" = absent ] || fail "second remove is absent"
! grep -q "member remove" "$t/calls" || fail "removed something on the second run"
# a name that is only the start of another name removes nothing
members
[ "$("$script" remove lab-cp)" = absent ] || fail "a partial name must not match"

# a member that was added but never started: no name, no client URL
members
echo "4d5e6f7a8b9c0d1e, unstarted, , https://192.168.1.64:2380, , false" >> "$t/members"
[ "$("$script" health-except lab-cp-2)" = healthy ] || fail "an unstarted member has no endpoint to ask"
[ "$("$script" started)" = 3 ] || fail "an unstarted member does not count as started"

# no etcd on this node
members; touch "$t/no-etcd"
if "$script" started 2>/dev/null; then fail "must fail without an etcd container"; fi
# usage
rm -f "$t/no-etcd"
if "$script" 2>/dev/null; then fail "must fail without a command"; fi
echo "ok   etcd membership for node replacement (health, remove, resume, partial names, unstarted member)"
