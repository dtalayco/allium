# M4 lab check: VLANs on docker-sonic-vs (issue #43)

2026-12-06/07. Lab: sonic-lab generated with `tgen -s 2 -l 4 -h 2`
(2 spines, 4 leaves, 2 hosts per leaf), brought up by the POC's
`topo-up.sh` around it. The check is by hand on `leaf1`, before any M4
code depends on it: the go/no-go for the milestone as `doc/poc.md`
writes it. Every command below ran inside the lab; output is quoted
where it answers a question.

The starting state (the lab's `addressing.txt`): leaf1's host ports
carry `10.1.1.1/24` (Ethernet8, host1) and `10.1.2.1/24`
(Ethernet12, host2); the hosts hold `.2` in each /24 with the switch
port as gateway. Baseline routing verified first: host1 pings host3
(`10.2.1.2`), 0% loss.

## The steps, in the order P-14 predicts

1. **Remove the port addresses.** `config interface ip remove
   Ethernet8 10.1.1.1/24` (and the v6 address, and both for
   Ethernet12). All four return rc=0. After: the `INTERFACE|<port>|<ip>`
   keys are gone **and the bare `INTERFACE|Ethernet8` /
   `INTERFACE|Ethernet12` keys go with them** — `sonic-db-cli CONFIG_DB
   keys "INTERFACE|Ethernet8*"` prints nothing.
2. **Create the VLAN, add the members untagged, give the gateway.**
   `config vlan add 100`; `config vlan member add 100 Ethernet8 -u`
   (the untagged flag is `-u`, not a positional word); same for
   Ethernet12; `config interface ip add Vlan100 10.1.100.1/24`.
   CONFIG_DB then holds `VLAN|Vlan100`,
   `VLAN_MEMBER|Vlan100|Ethernet8` and `...|Ethernet12` each with
   `tagging_mode: untagged`, and `VLAN_INTERFACE|Vlan100|10.1.100.1/24`
   (plus the bare `VLAN_INTERFACE|Vlan100`). APPL_DB holds
   `VLAN_TABLE:Vlan100` and both `VLAN_MEMBER_TABLE` rows — vlanmgrd
   propagated everything. The kernel agrees: `ip addr show Vlan100` is
   UP with `10.1.100.1/24`, and `bridge vlan show` lists Ethernet8 and
   Ethernet12 as `100 PVID Egress Untagged`. No orchagent error in
   syslog for the whole sequence.
3. **Readdress the hosts.** `ip addr flush dev eth1; ip addr add
   10.1.100.2/24 dev eth1; ip route replace default via 10.1.100.1`
   on host1, `.3` on host2. Host-side only: no CONFIG_DB write.

## The questions, answered

1. **Do the two hosts reach each other?** Yes. host1 pings
   `10.1.100.3`: 3 of 3, rtt ~0.6 ms. L2 forwarding between the two
   untagged members works with no further configuration.
2. **Does a host on another leaf reach them?** Yes, both directions.
   host3 (leaf2) pings `10.1.100.2`: 3 of 3. host2 pings `10.2.1.2`:
   3 of 3. leaf1's FRR holds `10.1.100.0/24` "Known via connected"
   and advertises it; leaf2's route to the same prefix is "Known via
   bgp, distance 20". The fabric advertises the VLAN subnet with no
   extra configuration, matching the lab's rule that any switch-port
   subnet inside 10.0.0.0/8 is advertised.
3. **Which keys, in what order, and what if the order is wrong?**
   Order as above: `INTERFACE|<port>|<ip>` removals first, then
   `VLAN|`, `VLAN_MEMBER|` (untagged), `VLAN_INTERFACE|`. Two wrong
   orders were tried on purpose, both before step 1:
   - **The CLI refuses.** `config vlan member add 100 Ethernet8` while
     Ethernet8 carries an address: `Error: Ethernet8 is a router
     interface!`, rc=2, nothing written to CONFIG_DB. The CLI enforces
     P-14's order at the door.
   - **A raw CONFIG_DB write is worse.** Writing
     `VLAN_MEMBER|Vlan100|Ethernet8` directly (redis, db 4) while the
     address stands: the key is accepted, vlanmgrd propagates it to
     APPL_DB, and orchagent then logs, every second, `addBridgePort:
     Cannot create bridge port, interface Ethernet8 is a router port`,
     plus `ERR ... SAI_API_HOSTIF, status: SAI_STATUS_FAILURE`. The
     member exists in every database and never joins the VLAN. The
     state is describable (key present, bridge port absent, orchagent
     erroring) — which is what #46 must stop on and #47 must report —
     but it is a half-applied world, so the driver must write in order
     and never rely on the switch refusing.
4. **Restart? Clean undo?** No restart: every step was hot —
   vlanmgrd, orchagent and FRR reacted on their own and the pings
   worked without touching a service. Undo: `config interface ip remove
   Vlan100 ...` and `config vlan member del 100 <port>` are clean;
   **`config vlan del 100` crashes in this image** — it deletes the
   CONFIG_DB key and then dies with `OSError: [Errno 8] Exec format
   error: 'docker'` from inside `config/vlan.py`. The key is gone but
   the command fails, so a driver must not call it: delete
   `VLAN|Vlan100` in CONFIG_DB (verified: CONFIG_DB and APPL_DB both
   empty afterwards). Addressing was restored with the lab's own
   `apply-addressing.sh -r` then `apply-addressing.sh` (idempotent,
   rc=0), and host1 pings host3 again with 0% loss. One caveat the
   script cannot know: addresses added by hand (the `10.1.100.x` on the
   two hosts) are not in the file and must be removed by hand — done,
   and both hosts verified back on their original addresses.

## Verdict

**Go.** M4 as `doc/poc.md` writes it is buildable on this lab: the
ordering P-14 predicts is the ordering the switch enforces or punishes,
L2 and routed reachability both work with no extra configuration,
nothing needs a restart, and undo is clean with two known quirks the
code must respect: never call `config vlan del` (delete the CONFIG_DB
key instead), and never write a member key while the port still
carries an address (the CLI refuses; a raw write half-applies).

Those two quirks are inputs to #45 and #46: the plan's step order, and
the driver's refusal to write a member before its port's addresses are
gone.

## Addendum (2026-12-07): the bare keys, proven for the raw driver

#46 writes CONFIG_DB keys directly instead of calling the CLI, so the
bare keys the CLI maintained had to be re-proven by hand on leaf1:

* **`INTERFACE|<port>` (bare) makes the port a router port even with
  no address on it.** With the address keys removed and the bare key
  standing, a raw `VLAN_MEMBER` write propagates to APPL_DB but
  orchagent keeps logging `Cannot create bridge port, interface
  Ethernet8 is a router port`. Deleting the bare key stops the errors
  at once: `Add bridge port Ethernet8 to default 1Q bridge`. So the
  driver's remove-address deletes the address key and, when it was the
  port's last address, the bare key too — the CLI's end state.
* **`VLAN_INTERFACE|Vlan<vid>` (bare) is what configures the
  gateway.** The prefixed `VLAN_INTERFACE|Vlan100|10.1.100.1/24` key
  alone never lands: Vlan100 comes up without the address. Adding the
  bare key puts `10.1.100.1/24` on Vlan100 in the kernel. The driver's
  add-gateway writes both keys, remove-gateway deletes both.
* **Restoring is symmetric.** Recreating the bare `INTERFACE|<port>`
  key and the address keys puts the address back on the port
  (`10.1.1.1/24` returned to Ethernet8). The driver's restore-address
  writes both.
* **VLAN 1 cannot be managed in this image.** It is the bridge's
  default VLAN: deleting `VLAN|Vlan1` runs `bridge vlan del vid 1 dev
  Bridge self`, which the kernel refuses (`Operation not supported`),
  and the failed delete jams vlanmgrd's queue — every later VLAN and
  member event is dropped until `supervisorctl restart vlanmgrd`. A
  create with VLAN 1 also misbehaved: the VLAN and its gateway landed,
  its members never propagated. The controller therefore allocates and
  accepts VLAN IDs 2..4094 (`model.MinVLANID`).
* APPL_DB holds no `VLAN_INTERFACE_TABLE` row in this image; the
  gateway's proof is the kernel (`ip addr show Vlan100`), as above.
* **Deleting a member that was created seconds before throws.** The
  image's vlanmgrd runs real bridge commands when a `VLAN_MEMBER` key
  goes (`bridge vlan del vid … dev …`, `ip link set … nomaster`), and
  in this container that fails with `RTNETLINK answers: Operation not
  supported` when the kernel bridge has not settled — the exception
  jams vlanmgrd's queue — every later VLAN and
  member event is dropped until `supervisorctl restart vlanmgrd`. A
  member deleted minutes after its create, once the bridge shows it,
  deletes cleanly (CONFIG_DB, APPL_DB and the kernel bridge all
  follow, no exception).
* **A burst of writes loses the member events.** Writing the VLAN and
  its members within the same second, the member events are dropped
  silently — no APPL_DB row, no error: the member handler runs before
  the VLAN is registered in vlanmgrd and skips it. Deleting such a
  member then throws (the bridge never had it) and jams the queue.
  The driver therefore paces its writes, one second apart
  (`sonic.stepInterval`); at that pace the whole lifecycle — create,
  propagation, delete, restore — is clean, proven on leaf1 both at
  two seconds and at one. The M4 scenario paces too and is clean.
  This is the same class of quirk as `config vlan del`: the image's
  VLAN machinery is rough, and the driver must not depend on it being
  graceful.
