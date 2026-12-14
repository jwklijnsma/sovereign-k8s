# Router protection

Everything under `*.apps.<cluster>.<domain>` (the console, the login page, the update service
and your own routes) passes the router. With `router.protection` the router limits what one
client address may do, so a single client, a broken script or an attacker cannot use up the
router or the applications behind it. It is on by default.

```yaml
router:
  protection:
    enabled: true
    rate_limit:
      average: 100          # requests per period, per client address
      period: 1s
      burst: 300            # short peaks
    max_open_requests: 200  # requests one client address may have open at once
    security_headers: true
```

Run `./sk8s.sh deploy addons` after changing it; the routers restart one by one.

| Option | Default | What it does |
|---|---|---|
| `enabled` | `true` | Switches all of the below on or off. |
| `rate_limit.average` | `100` | Requests per `period` a client address may make over time. More gets `429 Too Many Requests`. |
| `rate_limit.period` | `1s` | The period `average` counts over (`1s`, `1m`, ...). |
| `rate_limit.burst` | `300` | How many requests may come at once before the limit bites. Opening the console is a burst. |
| `max_open_requests` | `200` | Requests one client address may have open at the same time: log streams, uploads and slow requests count for as long as they last. This is what stops slow-request attacks from one address. |
| `security_headers` | `true` | `Strict-Transport-Security` (one year, subdomains included) and `X-Content-Type-Options: nosniff` on every answer. |

## How it counts

Per client address: the address of the TCP connection, never an `X-Forwarded-For` header (a
client can write anything in there). People behind one NAT address share one limit, so raise
`average` and `burst` when a whole office works through one address.

The limits are applied when the router sees the client's own address. That is the case with
`vip.provider: keepalived` (the default): the router runs on the host network of the ingress
nodes. With `vip.provider: kube-vip` the router sits behind a Service and every client arrives
with a node's address; the limits are then left out (the installer says so) and only the
security headers are set.

Each router node counts for itself. With two ingress nodes only one holds the apps VIP at a
time, so in practice the configured numbers are what a client gets.

## What this does not do

It protects the router and the applications from too many **requests**. It is not a full
defence against denial of service:

- A flood of packets that fills the uplink has to be stopped before it reaches the site, by
  your network provider or a scrubbing service.
- Many addresses each staying under the limit (a distributed attack) pass. Blocking known
  attackers needs a reputation service; inspecting request content needs a web application
  firewall. Neither is part of sovereign-k8s yet.
- The Kubernetes API (`api.<cluster>.<domain>:6443`) does not pass the router. The API server
  has its own limits (API Priority and Fairness); keep port 6443 reachable from your
  management network only.

## Checking

```bash
kubectl -n sk8s-ingress logs ds/traefik | grep '" 429 '     # who is being limited
for i in $(seq 1 500); do curl -sk -o /dev/null -w '%{http_code}\n' https://console.apps.lab.example.eu/; done | sort | uniq -c
```
