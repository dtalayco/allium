# M0: SONiC Access in sonic-lab

*Findings from issue #6, 2026-12-01. Lab: mestery/sonic-lab at
`eb388e5`, `tgen -s 2 -l 4 -h 1`, `docker-sonic-vs` image
`master.0-dirty-20261012.122350` (arm64), Colima on macOS.*

## Summary

There are no blockers for the heat map. Everything the POC needs for M1
and M2 is in Redis on each switch: Interface state, LLDP neighbors
and port counters. Counters track traffic. Two things are needed
first, and `poc/lab/switch-init.sh` does both on every switch boot:

1. **Port counter polling is off.** COUNTERS_DB has no port counters
   until `counterpoll port enable` is run on each switch.
2. **Redis listens on localhost only.** A `socat` forwarder on port
   6380 makes it reachable from the lab network.

Both are assumptions about the switches Allium manages. They are
listed, with the others the POC makes, in "Assumptions about managed
switches" below.

Changes worth making in sonic-lab are listed at the end. They are
for the human to take upstream.

The lab comes up with `make topo-up` and goes down with
`make topo-down`, both run from `poc/` with `SONIC_LAB` set. Bringing
it up takes about 40 s on this machine. That includes host
addressing, which waits for every switch's ready marker.

## 1. Reaching the switches' management interfaces

Each switch is a pair of containers. `sonic-<sw>` runs SONiC and uses
`network_mode: service:<sw>-linux`, so its `eth0` is the
`<sw>-linux` container's interface on the compose network
`<lab>_default` (here `allium-lab_default`, 172.18.0.0/16).

* **From the macOS host: not reachable.** Colima does not route to
  container networks.

  ```
  $ nc -z -G 2 172.18.0.8 6379 && echo reachable || echo "not reachable"
  not reachable
  ```

* **From a container on the lab network: reachable.** This is how the
  controller should run against the lab: as a container attached to
  `allium-lab_default`. `topo-up.sh` prints each switch's management IP.
  IPs change on every bring-up, so the controller must be configured
  from `docker inspect` (see `switch_mgmt_ip` in `poc/lab/lab-env.sh`)
  rather than from fixed addresses.
* Webmesh is published to the host at `localhost:8092`.
* No `sshd` is running in the switch, and the image has no gNMI
  server (see 5). Neither offers another way in.

## 2. Redis: reachability and keys

Redis 7.0.15 runs in each `sonic-<sw>` container, bound to localhost
only:

```
$ docker exec sonic-leaf1 ss -ltnp | grep 6379
LISTEN 0 511 127.0.0.1:6379 0.0.0.0:*  users:(("redis-server",pid=89,fd=6))
LISTEN 0 511     [::1]:6379    [::]:*  users:(("redis-server",pid=89,fd=7))
$ docker run --rm --network allium-lab_default redis:7.4.2-alpine \
    redis-cli -h 172.18.0.8 -n 4 hget 'PORT|Ethernet0' speed
Could not connect to Redis at 172.18.0.8:6379: Connection refused
```

**Workaround (in `switch-init.sh`, assumption A2).** Forward TCP 6380
to the Redis Unix socket. This leaves SONiC's own Redis config
untouched. Tried by hand first:

```
$ docker exec -d sonic-leaf1 socat TCP-LISTEN:6380,fork,reuseaddr \
    UNIX-CONNECT:/var/run/redis/redis.sock
$ docker run --rm --network allium-lab_default redis:7.4.2-alpine \
    redis-cli -h 172.18.0.8 -p 6380 -n 4 hget 'PORT|Ethernet0' speed
100000
```

Database numbers come from
`/var/run/redis/sonic-db/database_config.json`: APPL_DB 0,
COUNTERS_DB 2, CONFIG_DB 4, STATE_DB 6. A Driver should read them
from that file (or `SONIC_DB_CONFIG`) rather than hard-code them.

### Keys the SONiC Driver needs

| What | DB | Key | Fields |
|---|---|---|---|
| Interface list, admin, oper, speed, MTU | APPL_DB | `PORT_TABLE:<name>` | `admin_status`, `oper_status`, `speed` (Mbps), `mtu`, `alias` |
| Configured admin, speed | CONFIG_DB | `PORT\|<name>` | `admin_status`, `speed`, `alias` (no `mtu` here) |
| Port state, kernel view | STATE_DB | `PORT_TABLE\|<name>` | `netdev_oper_status`, `admin_status`, `mtu`, `speed` |
| LLDP neighbor | APPL_DB | `LLDP_ENTRY_TABLE:<local port>` | `lldp_rem_chassis_id`, `lldp_rem_port_desc`, `lldp_rem_port_id`, `lldp_rem_sys_name`, `lldp_rem_man_addr` |
| Own LLDP identity | APPL_DB | `LLDP_LOC_CHASSIS` | `lldp_loc_chassis_id`, `lldp_loc_sys_name`, `lldp_loc_man_addr` |
| Port name to counter OID | COUNTERS_DB | `COUNTERS_PORT_NAME_MAP` | `<name>` → `oid:0x…` |
| Port counters | COUNTERS_DB | `COUNTERS:<oid>` | `SAI_PORT_STAT_IF_{IN,OUT}_{OCTETS,UCAST_PKTS,ERRORS,DISCARDS}` and others (41 fields) |

APPL_DB `PORT_TABLE` has everything #7 needs in one hash:

```
$ docker exec sonic-leaf1 redis-cli -n 0 hgetall PORT_TABLE:Ethernet0
alias fortyGigE0/0   index 0   lanes 25,26,27,28   speed 100000   subport 0
oper_status up   flap_count 1   mtu 9100   admin_status up
last_up_time Tue Dec 01 21:17:52 2026
```

Notes for #7:

* **Every switch has 32 front-panel ports** (`Ethernet0` to
  `Ethernet124`), from the KVM platform. Only the cabled ones are oper
  up. Uncabled ports are admin up and oper down:
  `PORT_TABLE:Ethernet12` gives `up down 100000 9100 fortyGigE0/12`.
* **`PORT_TABLE` has two non-port keys**, `PortConfigDone` and
  `PortInitDone` (34 keys in all). Filter to keys that have a
  `CONFIG_DB PORT|<name>` entry, or to names matching `Ethernet*`.
* **Speed is in Mbps.** `100000` means 100G, even though the alias
  says `fortyGigE`. The Driver converts to bps.

## 3. Counters and traffic

Before polling was enabled, COUNTERS_DB had the name maps but no
`COUNTERS:<oid>` hashes. `counterpoll show` listed nothing, and
CONFIG_DB had no `FLEX_COUNTER_TABLE` keys. On a full SONiC system a
boot-time step (`flex_counter_delay` / `enable_counters`) turns these
on, but this image starts SONiC under supervisord and skips it.

```
$ docker exec sonic-leaf1 sh -c 'counterpoll port enable; counterpoll port interval 1000; counterpoll show'
Type         Interval (in ms)  Status
---------  ------------------  --------
PORT_STAT                1000  enable
```

After that, counters update every second and track traffic. Here
200 pings with a 1400-byte payload go from host1 (leaf1) to host4
(leaf4) and back:

```
== before
leaf1:Ethernet8 in=289054 out=291483     (host1 port)
leaf1:Ethernet0 in=9189   out=297810     (to spine1)
leaf1:Ethernet4 in=297368 out=8898       (to spine2)
spine1:Ethernet0 in=297930 out=9049
spine2:Ethernet0 in=9108   out=297334
leaf4:Ethernet8 in=289124 out=291483     (host4 port)
== after
leaf1:Ethernet8 in=577524 out=579883
leaf1:Ethernet0 in=9267   out=586288
leaf1:Ethernet4 in=585768 out=8976
spine1:Ethernet0 in=586408 out=9127
spine2:Ethernet0 in=9186   out=585734
leaf4:Ethernet8 in=577524 out=579883
```

* **Counts are exact.** leaf1's host port gained 288,470 octets in.
  That is 200 × 1442 bytes (payload, ICMP, IP and Ethernet headers),
  plus a little background traffic.
* **Both ends of a Link agree.** leaf1:Ethernet0 out matches
  spine1:Ethernet0 in.
* **ECMP is already visible.** Requests left leaf1 through spine1 and
  replies returned through spine2. The heat map will show this.
* **Hosts have no `iperf3`** (known risk in poc.md). `ping -i 0.01
  -s 1400` is enough to move counters. Sustained load for M3 still
  needs iperf3 in the host image.

## 4. LLDP

LLDP runs on every switch (`lldpd`, `lldp-syncd`, `lldpmgrd` under
supervisord). Neighbors appear in APPL_DB about 30 s after boot.
All 16 reports (8 Links × 2 ends) are consistent with `topology.yml`
once mapped as described below:

```
spine1:Ethernet0  -> leaf1:Ethernet0  (chassis=fe:19:1e:2d:5f:66 port_id=fortyGigE0/0 sys_name=1fd38a7156eb)
spine2:Ethernet0  -> leaf1:Ethernet4  (chassis=fe:19:1e:2d:5f:66 port_id=fortyGigE0/4 sys_name=1fd38a7156eb)
leaf1:Ethernet0   -> spine1:Ethernet0 (chassis=22:16:08:84:2e:53 port_id=fortyGigE0/0 sys_name=467c2a453179)
...
```

### Mapping LLDP to Allium names (question from #13)

* **`lldp_rem_sys_name` is not usable.** It is the container hostname,
  a random Docker ID such as `467c2a453179`. CONFIG_DB
  `DEVICE_METADATA|localhost` has no `hostname`.
* **`lldp_rem_port_id` is the alias** (`fortyGigE0/4`), not the port
  name.
* **`lldp_rem_port_desc` is the port name** (`Ethernet0`). It would
  change if an Interface description were configured, which the lab
  does not do.
* **`lldp_rem_chassis_id` is the remote switch's MAC**
  (`DEVICE_METADATA|localhost` `mac`, and `LLDP_LOC_CHASSIS`
  `lldp_loc_chassis_id` on that switch). MACs are random per container,
  so they **change every time the lab is recreated**.
* `lldp_rem_man_addr` gives the remote management IP plus loopback
  (`172.18.0.6,fd00:0:0:fde8::1`). It also changes per bring-up.

**Recommendation for #7 and #8.** The SONiC Driver should resolve a
neighbor by chassis ID. The controller learns each managed switch's
chassis ID from its `LLDP_LOC_CHASSIS` (or `DEVICE_METADATA` `mac`)
at connect time. It builds chassis ID → DeviceID, and maps
`lldp_rem_port_desc` to the remote Interface name. A neighbor whose
chassis ID matches no managed switch is reported with an unknown
remote. This needs no lab change.

Setting switch hostnames in sonic-lab would make `sys_name`
meaningful too, but chassis ID is the more robust key.

So `driver.Neighbor` keeps its current shape. The resolution happens
inside the SONiC Driver, which needs the chassis map. Either the
Driver is given that map, or #8 resolves neighbors itself, in which
case `Neighbor` should carry the remote chassis ID. That is a choice
for #7 and #8.

### Hosts

Hosts do not run LLDP. Leaf host ports (`Ethernet8`) have no
`LLDP_ENTRY_TABLE` entry. Discovered State will therefore not contain
host Links, while Intended State from `topology.yml` will. #9's
diff must not report these as missing. Either exclude host Links, or
mark them as not discoverable.

### Link flap timing

A Link is flapped through webmesh (key format below), and oper state
and LLDP are watched on both ends:

```
down: {"link_id":"spine2-linux:Ethernet0<->leaf1-linux:Ethernet4","state":"down"}
  t+  0.1s  spine2:Ethernet0 oper=down lldp=yes  leaf1:Ethernet4 oper=down lldp=yes
  t+109.4s  spine2:Ethernet0 oper=down lldp=no   leaf1:Ethernet4 oper=down lldp=no
up:   {"link_id":"spine2-linux:Ethernet0<->leaf1-linux:Ethernet4","state":"up"}
  t+  0.1s  spine2:Ethernet0 oper=up   lldp=no   leaf1:Ethernet4 oper=up   lldp=no
  t+ 30.5s  spine2:Ethernet0 oper=up   lldp=yes  leaf1:Ethernet4 oper=up   lldp=yes
```

* **Oper state follows a flap within 0.1 s.** LLDP entries survive a
  link-down for about 110 s, until the 120 s TTL expires. They
  return within about 30 s of link-up.
* **For #8 and #9 (G-7):** LLDP alone lags a flap by up to two
  minutes. Discovery should combine LLDP with oper state: treat a
  Link as down when either end is oper down, even if LLDP still
  lists it.
* **Webmesh link keys** are
  `<deviceA>-linux:<port><-><deviceB>-linux:<port>`, with endpoints
  in `topology.yml` order, and must be URL-encoded. The sonic-lab
  README example (`spine1-leaf1`) is out of date.

## 5. gNMI (time-boxed)

Not available in `docker-sonic-vs`. No gNMI or telemetry process runs,
and no server binary is in the image. Only YANG models
(`sonic-gnmi.yang`, `sonic-telemetry.yang`) and empty
`deb-systemd-helper` directories are present. Full SONiC runs gNMI in
a separate `docker-sonic-gnmi` container, which sonic-lab does not
include.

```
$ docker exec sonic-leaf1 supervisorctl status | grep -i -E 'gnmi|telemetry'
(nothing)
$ docker exec sonic-leaf1 ss -ltn | grep -E ':(8080|50051) '
(nothing)
```

Trying gNMI would mean building and running the gNMI container
for arm64 alongside each switch, sharing its Redis socket. That is
beyond the time box, so the POC stays on Redis for M1 and M2, as
poc.md recommends. Note for P-11: gNMI in the lab is a sonic-lab
feature request, not a configuration change.

## How the POC changes the switches

Everything the POC changes on a switch is in one file,
`poc/lab/switch-init.sh`. `topo-up.sh` writes a
`docker-compose.override.yml` into the generated lab directory, and
Docker Compose reads it automatically. The override does three things
for each `sonic-<switch>` service:

* mounts the script at `/allium/switch-init.sh`;
* sets `COUNTER_POLL_MS` and `REDIS_FWD_PORT`;
* wraps the entrypoint as
  `rm -f /tmp/sonic-lab-ready; /allium/switch-init.sh & exec "$@"`,
  followed by sonic-lab's original entrypoint and arguments.

The script waits for sonic-lab's ready marker, then applies the
changes. Removing the marker first means a marker from an earlier
boot can't be mistaken for this one. sonic-lab's own files are not
modified. Because the script runs from the entrypoint, a restarted
switch re-initializes without `make topo-up`:

```
$ docker restart sonic-leaf2
leaf2 re-initialized 27s after restart
$ docker logs sonic-leaf2 2>&1 | grep allium-init
allium-init: waiting for /tmp/sonic-lab-ready
allium-init: enabling port counter polling every 1000 ms
allium-init: forwarding TCP 6380 to the Redis socket
(the same three lines again after the restart)
```

The init script's log lines go to `docker logs sonic-<switch>`.

## Assumptions about managed switches

What Allium may assume about the Devices it manages is an open design
question. Fewer assumptions are better. The POC may run a custom
init script on its SONiC switches, and an Allium daemon on switches
or hosts may be investigated. This table is the POC's running list.
Add to it whenever POC work relies on, or changes, something on a
switch.

Kinds:

* **Standard:** stock SONiC behavior or configuration any operator
  could apply.
* **Lab only:** instrumentation acceptable in the POC that a
  production switch would not have.
* **Agent:** needs Allium software on the Device.

| # | Assumption | Kind | Where | Needed for | Production SONiC |
|---|---|---|---|---|---|
| A1 | Port counter polling is enabled (1 s) | Standard | `switch-init.sh` | M2 telemetry; `telemetry.RefreshPeriod` assumes 1 s | On by default (interval usually 1–10 s). The lab image skips the boot step that enables it. |
| A2 | Redis (CONFIG_DB, APPL_DB, STATE_DB, COUNTERS_DB) is reachable from the controller | Lab only | `switch-init.sh` (socat forwarder) | M1 Driver | Not exposed. The supported remote paths are gNMI and SSH. |
| A3 | LLDP runs on front-panel ports | Standard | none (default) | #8 discovery | On by default |
| A4 | Redis key layout as in the table in section 2 | Standard | the SONiC Driver | M1, M2 | SONiC-internal. It can change between releases (P-11). |
| A5 | The controller can reach each switch's management IP | Standard | the lab network | everything | Normal, but it depends on the management network (P-24) |
| A6 | The switch MAC (`DEVICE_METADATA\|localhost` `mac`) equals its LLDP chassis ID | Standard | the SONiC Driver (`ChassisID` fallback) | M1 discovery | SONiC's default. Used only before LLDP has started. |
| A7 | A neighbor's `lldp_rem_port_desc` is its port name (no Interface descriptions configured) | Lab only | the SONiC Driver (`Neighbors`) | M1 discovery | A configured description replaces it. #22 removes this by resolving the alias. |
| A8 | COUNTERS_DB counters only go up, except when a port is recreated, a counter wraps or the switch restarts; `sonic-clear counters` doesn't touch them | Standard | `telemetry` (reset detection) | M2 rates | `sonic-clear` keeps a snapshot and subtracts it for display |

**A2 is the assumption to retire.** It holds only because the POC
controls the lab. Two options need nothing beyond stock SONiC:

* **SSH** with `sonic-db-cli` / `redis-cli`. sshd is standard on
  SONiC (installed but not running in this image), and P-11 already
  names SSH as today's baseline. It costs a process per query or a
  long-lived session per switch.
* **gNMI.** This is the P-11 leaning, but not available in
  `docker-sonic-vs` (section 5).

Running the Driver as an agent on the switch (P-12, option 3) would
also remove A2, but it adds an Agent-kind assumption instead. This
is worth deciding on #7 before the SONiC Driver commits to direct
Redis. The proposal that would own the general question is drafted
in #17.

## Other findings

* **Host addressing is lost when a switch restarts.** This is
  sonic-lab behavior (tgen README: nothing calls `config save`).
  Re-run `apply-addressing.sh` in the lab directory. `switch-init.sh`
  does not restore it.
* **One lab per machine.** tgen uses fixed container names
  (`sonic-leaf1`, `webmesh`, ...) and a fixed host port (8092). A
  stopped container from any other sonic-lab lab blocks bring-up.
  `topo-up.sh` checks for this and names the conflicting containers.
* **tgen output must sit inside the sonic-lab checkout** (compose
  uses `context: ..`). `topo-up.sh` generates into
  `$SONIC_LAB/allium-lab/`, which leaves an untracked directory
  there.
* **Host interface names differ between files.** `topology.yml` lists
  host ports as `Ethernet0`, while the host's interface is `eth1`
  (`addressing.txt`). #9 should take host names from `topology.yml`
  and not expect them to match anything on the host.

## Suggested sonic-lab changes

None of these block the POC. They are listed for the human to take
upstream, per CLAUDE.md:

1. Enable port counter polling at boot in `sonic_entry.sh`.
2. Make Redis reachable on the management network as an option, for
   example a bind address or a forwarder in `sonic_entry.sh`.
3. Set each switch's hostname (the `hostname:` of `<sw>-linux`, and
   `DEVICE_METADATA|localhost` `hostname`), so LLDP `sys_name` is the
   switch name.
4. Let tgen prefix container names and choose the webmesh host port,
   so labs can coexist. Allow output outside the checkout.
5. Fix the webmesh link key example in the README.
6. Add `iperf3` to `Dockerfile.host` (already a known risk in
   poc.md).
