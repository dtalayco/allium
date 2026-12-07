# The VLAN reachability matrix — what routes, measured

Issue #59, after M4 merged. M4 proved one network carries traffic
(`m4-virtual-networks.md`, `m4-api-lab-run.md`). This note measures what the rest of the lab does when Virtual Networks exist on
host-facing interfaces. It is the reachability characterization #58
(creating the VLAN interface on member hosts at apply) designs
against. Every cell below is a ping the lab answered or refused,
recorded by `poc/lab/vn-matrix.sh` (`make vn-matrix`, controller
running). Two consecutive full runs produced the table, and the run
ends with the lab verified back at baseline.

## The method

- **The scene, two scenes.** The lab's leaves have exactly two
  host-facing ports, and the cells need more than one VLAN at a time
  in some places, so the script runs two scenes:
  - *Scene A* — two VLANs at once, one per leaf: `matred` on leaf1
    (gateway 10.1.100.1/24, members host1 host2) and `matblue` on
    leaf2 (gateway 10.2.100.1/24, members host3 host4). host5
    (leaf3) and host7 (leaf4) keep the lab addressing: not members,
    the routed tests.
  - *Scene B* — a one-member VLAN: `matwhite` on leaf1 (gateway
    10.1.200.1/24, member host1 only), so host2 stays outside the
    VLAN **on the VLAN's own switch** — the same-switch routed cells.
- **The networks come from the controller** (create, apply through
  the API — the write path is dogfooded, and every network in the
  scene is one the controller knows). The hosts move with
  `vn-readdress.sh` — the pattern until #58 gives the controller the
  hosts — and each scene records its own state file, so a scene's
  teardown restores exactly its hosts. `vn-readdress.sh in` grew an
  optional member-port filter for scene B; the default (every host
  on the switch) is unchanged, and `vn-traffic` still passes with it.
- **The measurement.** Five packets per cell (`ping -c 5 -W 2` from
  the host container); if nothing answers, one retry after three
  seconds (the ARP and the bridge settling), and the loss the last
  attempt returned is recorded. A cell that fails is recorded and
  the run goes on — a failure is data, not a stopped run.

## The matrix (15 cells, both runs identical)

| Cell | From | To | Result | Loss |
|---|---|---|---|---|
| inside-red-fwd | host1 | 10.1.100.3 | pass | 0% |
| inside-red-rev | host2 | 10.1.100.2 | pass | 0% |
| inside-blue-fwd | host3 | 10.2.100.3 | pass | 0% |
| inside-blue-rev | host4 | 10.2.100.2 | pass | 0% |
| to-gw-red | host1 | 10.1.100.1 | pass | 0% |
| to-gw-blue | host3 | 10.2.100.1 | pass | 0% |
| routed-member-red | host5 | 10.1.100.3 | pass | 0% |
| routed-member-blue | host7 | 10.2.100.3 | pass | 0% |
| routed-gw-red | host5 | 10.1.100.1 | pass | 0% |
| routed-gw-blue | host7 | 10.2.100.1 | pass | 0% |
| vlan-to-vlan | host1 | 10.2.100.3 | pass | 0% |
| same-sw-to-lab | host1 | 10.1.2.2 | pass | 0% |
| same-sw-lab-to-member | host2 | 10.1.200.2 | pass | 0% |
| to-gw-white | host1 | 10.1.200.1 | pass | 0% |
| routed-member-white | host5 | 10.1.200.2 | pass | 0% |

The non-members keep their lab addressing throughout, and the script
asserts it: host5 on 10.3.1.2, host7 on 10.4.1.2, host2 on 10.1.2.2
in scene B. Reach to a VLAN from a non-member is **routed traffic,
never membership**. That is the distinction `vn-traffic.sh` draws,
now measured from two other leaves and from the VLAN's own switch.

## What each group of cells proves

**Inside the VLAN (L2).** The four inside cells are the switch
bridging between untagged member ports of one VLAN. No routing is
involved and none is needed: the members are on one leaf, the VLAN
is one broadcast domain, and the hosts answer each other directly.
Symmetric, as the VLAN is.

**The gateway (the SVI answers).** Each VLAN's gateway address is
the leaf's VLAN interface, and it answers from a member host at 0%
loss — the interface is up and attached to the VLAN, which is also
what makes the routed cells work.

**Routed cells across the fabric (the advertisement's promise,
measured).** `m4-vlan-check.md` question 2 found the fabric
advertises switch-port subnets inside 10.0.0.0/8 and fd00::/32, and
said a VLAN interface's subnet had not been measured. It is: host5
on leaf3 reaches a member on leaf1, and host7 on leaf4 reaches a
member on leaf2, at 0% loss, with no configuration beyond the
network itself. The advertisement carries the **VLAN interface's**
connected subnet the same way it carries a router interface's. This
is the run's riskiest unknown, answered on the first try — and it is
the fact #58 designs against: a host that merely **has an address**
in the VLAN subnet is reachable from the whole lab, with no fabric
config at all.

**VLAN to VLAN across the fabric.** host1 (matred, leaf1) reaches
host4's address in matblue (leaf2) at 0% loss: two VLAN subnets,
each advertised by its own leaf, route to each other through the
spines like any two routed subnets. Isolation between VLANs is not
a fabric property here — the fabric routes between them; what keeps
two VLANs apart is that they are different subnets and hosts join
one at a time. (A host in both would need two interfaces or a
bridge; nothing in this run does that.)

**Same-switch routed cells (scene B).** host1, inside matwhite's
VLAN (10.1.200.0/24), reaches host2's lab address (10.1.2.2) at 0%
loss — and back. No spine is involved: leaf1 routes between its own
VLAN interface's subnet and its router interface's connected subnet
(Ethernet12 holds 10.1.2.1/24 while host1 sits in the VLAN). A leaf
routes between everything directly connected to it, VLAN or not.

## What the API cannot express (named, not forced)

- **An IPv6 VLAN interface.** The model carries one gateway prefix
  per network and `ValidateVirtualNetwork` keeps gateways inside
  10.0.0.0/8 (`poc/internal/model/vnet.go`), so a VLAN with an
  fd00:: gateway does not exist in this controller. The v6 cells
  (inside-VLAN v6, routed v6) are therefore not in the matrix —
  this is a model boundary, not a lab limitation. If #58 or a later
  milestone wants v6 VLANs, the gateway field is where it starts.
- **Two two-member VLANs on one leaf.** Two host-facing ports per
  leaf, so scene A puts one VLAN per leaf. A one-member pair on one
  leaf is expressible (scene B is half of one), but then no
  inside-VLAN cell exists on that leaf — which is why the same-switch
  cells live in their own scene instead.
- **A host in two VLANs.** No cell attempts it; the model gives a
  host one eth1 in the lab's wiring.

## What this means for #58

The host-side VLAN interface is the **only** missing piece: routing
across the fabric, same-switch routing, and the gateway's answers all
work the moment a host has an address in the subnet. #58 (behind
#60's Driver seam, per the owner) needs to add the address and the
pool route on the host and put them back at delete — no switch-side
or fabric-side change. The restore path matters as much as the
create: scene B shows a non-member on the VLAN's own leaf is still
reachable through the leaf's routing, so a delete that restores the
lab addressing must land cleanly for those cells to keep working —
the teardown verification in `vn-matrix.sh` (no VLAN keys, baseline
ping answering) is the check #58's delete should keep passing.

## Corrections to the earlier notes

None needed: `m4-vlan-check.md` question 2's prediction held for
VLAN interfaces exactly as measured here. `vn-traffic.sh`'s routed
check ("the fabric may not advertise the prefix yet") is now
measured: it advertises, from two leaves, at 0% loss — the script's
both-facts reporting (not a member, and routed reach) stays as it
is.

## The fail path, demonstrated

A matrix that has never printed FAIL is a matrix nobody has seen
fail. `vn-matrix.sh --control` adds one cell aimed at 10.9.99.1, an
address no route in the lab reaches, and the run shows the fail path
end to end:

```
== the control cell: an address nothing routes to
  CELL                 FROM     TO               RESULT LOSS
  control-no-route     host5    10.9.99.1        fail   100%
== 16 cells measured, 1 failed — a failure is data for the note, not a stopped run
  baseline verified: no VLAN keys, host1 -> host2 answers
== MEASURED: the matrix ran; 1 cell(s) did not answer — the note records why
```

The exit code is still zero: the cell was measured, the run went on,
the hosts and networks came back, and the lab verified at baseline.
A FAIL row is the script doing its job — the note records why a cell
did not answer, and the run's promise (the lab back at baseline)
does not depend on any cell answering.

## Running it

```sh
cd poc && make controller-up     # lab up, controller up
make vn-matrix                   # the scene, the matrix, the teardown
```

The run pre-cleans both scene leaves first (a failed previous run
cannot poison the next), records each cell's loss, asserts the
non-members kept their lab addressing, and its exit code carries the
teardown's promise: zero only when the lab verifies back at baseline
(no `VLAN*` keys in CONFIG_DB on either leaf, and the baseline ping
host1 → host2 answering). A run that cannot verify fails loudly and
points at the README's recovery steps. A failing cell does not
change the exit code: a failure is data for this note, and the run
still restores.

One scheduling note, measured: `make lab-test` immediately after a
matrix run once saw its rate window open before the fabric fully
settled (`TestLabRates` wanted more than 160 kb/s of ping traffic
and saw the background only). Re-run a minute later, green. Give a
rate test a breath after a heavy scene; the matrix's own teardown
verification is not the thing that raced.
