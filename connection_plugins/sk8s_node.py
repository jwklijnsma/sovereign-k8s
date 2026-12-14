# sovereign-k8s: run Ansible on a cluster node through the Kubernetes API.
#
# Used by sk8s-updater (the in-cluster update agent), which has no SSH key:
# every command goes through `kubectl exec` into the node's short-lived
# node-shell pod (privileged, hostPID) and enters the host's namespaces with
# nsenter. Authentication and audit are the Kubernetes API's.
from __future__ import annotations

import shlex
import subprocess

from ansible.errors import AnsibleConnectionFailure, AnsibleError
from ansible.plugins.connection import ConnectionBase

DOCUMENTATION = """
name: sk8s_node
short_description: Run on a cluster node through kubectl exec and nsenter (no SSH)
description:
  - Runs commands and copies files on a Kubernetes node through its sovereign-k8s node-shell pod.
author: sovereign-k8s
options:
  pod:
    description: Name of the node-shell pod on the node.
    vars:
      - name: sk8s_node_pod
  namespace:
    description: Namespace of the node-shell pods.
    default: sk8s-node-shell
    vars:
      - name: sk8s_node_shell_namespace
  kubectl:
    description: kubectl binary (in-cluster credentials of the updater's service account).
    default: kubectl
    vars:
      - name: sk8s_kubectl_bin
"""

# Enter mount, UTS, IPC, network and PID namespaces of the host's init.
NSENTER = ["nsenter", "--target", "1", "--mount", "--uts", "--ipc", "--net", "--pid", "--"]


class Connection(ConnectionBase):
    transport = "sk8s_node"
    has_pipelining = True
    has_tty = False

    def _connect(self):
        if not self.get_option("pod"):
            raise AnsibleConnectionFailure("sk8s_node: no node-shell pod (sk8s_node_pod) for this host")
        self._connected = True
        return self

    def _exec(self, argv, stdin=None):
        cmd = [self.get_option("kubectl"), "exec", "-i", "-n", self.get_option("namespace"),
               self.get_option("pod"), "--"] + NSENTER + argv
        self._display.vvv("EXEC " + " ".join(shlex.quote(c) for c in cmd), host=self._play_context.remote_addr)
        p = subprocess.Popen(cmd, stdin=subprocess.PIPE if not hasattr(stdin, "read") else stdin,
                             stdout=subprocess.PIPE, stderr=subprocess.PIPE)
        out, err = p.communicate(None if hasattr(stdin, "read") else stdin)
        return p.returncode, out, err

    def exec_command(self, cmd, in_data=None, sudoable=True):
        super().exec_command(cmd, in_data=in_data, sudoable=sudoable)
        return self._exec(["/bin/sh", "-c", cmd], in_data)

    def put_file(self, in_path, out_path):
        super().put_file(in_path, out_path)
        with open(in_path, "rb") as f:  # streamed: binaries can be large
            rc, _, err = self._exec(["/bin/sh", "-c", f"cat > {shlex.quote(out_path)}"], f)
        if rc != 0:
            raise AnsibleError(f"sk8s_node: copying to {out_path} failed: {err.decode(errors='replace')}")

    def fetch_file(self, in_path, out_path):
        super().fetch_file(in_path, out_path)
        rc, out, err = self._exec(["cat", in_path])
        if rc != 0:
            raise AnsibleError(f"sk8s_node: fetching {in_path} failed: {err.decode(errors='replace')}")
        with open(out_path, "wb") as f:
            f.write(out)

    def close(self):
        self._connected = False
