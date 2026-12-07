# The VLAN reachability matrix — what routes, measured

Issue #59, after M4 merged. M4 proved one network carries traffic
(`m4-virtual-networks.md`, `m4-api-lab-run.md`). This note measures what the rest of the lab does when Virtual Networks exist on
host-facing interfaces. It is the reachability characterization #58
(creating the VLAN interface on member hosts at apply) designs
against. Every cell below is a ping the lab answered or refused,
recorded by `poc/lab/vn-matrix.sh` (`make vn-matrix`, controller
running), and every claim about why a cell behaves as it does points
at a line in `doc/poc-notes/matrix-evidence/dumps.txt` — the route
tables, the BGP entries and the neighbor tables the run itself
captured while the scene stood. The loss column is the ping's own
number, parsed from its output; nothing in the table is a default.

## The method

- **The scene, three scenes.** The lab's leaves have exactly two
  host-facing ports, and the cells need more than one VLAN at a time
  in some places, so the script runs three scenes. Before it touches
  the lab it counts the ports each scene leaf needs and says so when
  a leaf does not have them (review round 2, F12):
  - *Scene A* — two VLANs at once, one per leaf: `matred` on leaf1
    (gateway 10.1.100.1/24, members host1 host2) and `matblue` on
    leaf2 (gateway 10.2.100.1/24, members host3 host4). host5
    (leaf3) and host7 (leaf4) keep the lab addressing: not members,
    the routed tests. One routed v6 cell rides along between the two
    lab-addressed hosts, and one member-over-v6 cell measures what
    the move costs a member (below).
  - *Scene B* — a one-member VLAN: `matwhite` on leaf1 (gateway
    10.1.200.1/24, member host1 only), so host2 stays outside the
    VLAN **on the VLAN's own switch** — the same-switch routed cells.
  - *Scene C* — two one-member VLANs on one switch: `matpink` on
    leaf1 Ethernet8 (gateway 10.1.100.1/24, host1) and `matgreen`
    on leaf1 Ethernet12 (gateway 10.1.150.1/24, host2). The
    same-switch VLAN-to-VLAN cell, the isolation question measured
    rather than argued.
- **The networks come from the controller** (create, apply through
  the API, so the write path is dogfooded and every network in the
  scene is one the controller knows). Leftovers from a failed run
  are removed **through the controller first**, with each result
  checked (review round 1, F8). And the run **refuses to start** when
  the controller holds a network on a scene leaf that the scene does
  not own — the raw key fallback would destroy state the controller
  owns and leave it showing a network that is not there (review
  round 2, F2). The hosts move with `vn-readdress.sh` — the pattern
  until #58 gives the controller the hosts — and each scene records
  its own state file, so a scene's teardown restores exactly its
  hosts.
- **The measurement.** Five packets per cell (`ping -c 5 -W 2` from
  the host container). The loss is parsed from the ping's own
  output; an output that cannot be parsed is recorded as unparsed,
  never as a default (review round 1, F5). When a first attempt's
  output cannot be parsed, one retry follows after three seconds,
  and the row is marked `(retry)` — the mark says the first attempt's
  output could not be read, not that the cell recovered (review
  round 2, F13): a measured loss is never retried into a different
  verdict. The verdict comes from the measured loss: 0% passes, 100%
  fails, anything between is partial. A cell that fails is recorded
  and the run goes on.
- **The evidence.** After each scene's cells the run dumps the route
  tables for the scene's subnets — v4, and the v6 pool when named —
  on every leaf (`sonic-db-cli APPL_DB` keys plus `vtysh` routes and
  BGP entries), the members' and host5's own neighbor tables, and
  leaf1's VLAN neighbor keys — into `dumps.txt`. An ordinary run
  writes the dumps to a scratch directory, so it never rewrites a
  committed file; `--record` promotes a run into the tree, the run
  log tee'd beside the dumps with the same timestamp (review round
  2, F5). The note ties each paragraph to them.

## The matrix (20 cells, three scenes)

Nineteen VLAN cells and one lab baseline v6 cell, from the recorded
run (`matrix-evidence/run.txt`):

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
| routed-v6-lab * | host5 | fd00:0:4:1::2 | pass | 0% |
| member-no-v6 | host1 | fd00:0:4:1::2 | fail | 100% |
| same-sw-to-lab | host1 | 10.1.2.2 | pass | 0% |
| same-sw-lab-to-member | host2 | 10.1.200.2 | pass | 0% |
| to-gw-white | host1 | 10.1.200.1 | pass | 0% |
| routed-member-white | host5 | 10.1.200.2 | pass | 0% |
| vlan2vlan-same-sw | host1 | 10.1.150.2 | pass | 0% |
| to-gw-pink | host1 | 10.1.100.1 | pass | 0% |
| to-gw-green | host2 | 10.1.150.1 | pass | 0% |

\* `routed-v6-lab` runs between two non-members on leaves with no
VLAN — a lab baseline cell, not a VLAN cell (review round 2, F10).
`member-no-v6` is a VLAN cell: it measures what the move costs a
member, and it is the one cell expected not to answer — the run's
summary counts it, and the note records why.

The non-members keep their lab addressing throughout, and the script
asserts it: host5 on 10.3.1.2, host7 on 10.4.1.2, host2 on 10.1.2.2
in scene B. Reach to a VLAN from a non-member is **routed traffic,
never membership**. That is the distinction `vn-traffic.sh` draws,
now measured from two other leaves and from the VLAN's own switch.

The baseline check behind the exit code compares more than a ping:
no `VLAN*` keys in CONFIG_DB on either scene leaf, every scene
host's eth1 back on the lab addressing's **global** v4 and v6 with
its pool route, and the baseline ping answering (review round 1,
F3). The v6 comparison names global addresses only — the lab's eth1
holds no link-local at baseline (measured, review round 2, F4), and
a restore that happens to leave one must not fail the check. The
"verified" line prints only when all of it holds (round 1, F7), and
a failed restore counts against the exit code.

## What each group of cells proves, with the evidence

**Inside the VLAN (L2).** The four inside cells are the switch
bridging between untagged member ports of one VLAN, and the proof is
the members' own neighbor tables in the dump's scene A section:
host1 holds `10.1.100.3 dev eth1 lladdr 62:c7:24:00:e5:2c` — host2's
VLAN address at host2's MAC, resolved on-link — and host2 holds
`10.1.100.2 dev eth1 lladdr aa:68:e5:cc:16:4c`, host1's address at
host1's MAC. Each member saw the other's MAC directly; no router is
in the path, and none is needed. The leaf's own `NEIGH_TABLE:Vlan2`
entries (the dump carries them) are the switch's L3 view of the
members — what the VLAN interface uses — not the bridging evidence
(review round 2, F6). The switch-side FDB was tried and is not
citable in this image: the APPL_DB `FDB_TABLE` is empty and the
kernel bridge shows only self entries (measured), so the members'
tables carry the proof.

**The gateway (the SVI answers).** Each VLAN's gateway address is
the leaf's VLAN interface, and it answers from a member host — the
interface is up and attached to the VLAN, which is also what makes
the routed cells work.

**Routed cells across the fabric (the advertisement, measured).**
`m4-vlan-check.md` question 2 found the fabric advertises
switch-port subnets inside 10.0.0.0/8 and fd00::/32, and said a VLAN
interface's subnet had not been measured. The dump measures it: on
leaf3, across the fabric, `show ip route 10.1.100.0/24` reads
`Known via "bgp", distance 20`, and `show ip bgp 10.1.100.0/24`
shows the entry with two paths — the advertisement carries the
**VLAN interface's** connected subnet the same way it carries a
router interface's, learned by every other leaf. host5 on leaf3
reaches a member on leaf1 and host7 on leaf4 reaches a member on
leaf2 with no configuration beyond the network itself. This is the
fact #58 designs against: a host that merely **has an address** in
the VLAN subnet is reachable from the whole lab.

**The v6 pool routes too, and the member's v6 does not.** Two cells
measure the v6 story from both sides. `routed-v6-lab` (host5 to
host7's lab address, fd00:0:4:1::2) passes at 0%: the dump carries
leaf3's `show ipv6 route fd00:0:4:1::/64` reading `Known via "bgp"`
with two paths and the matching `show bgp ipv6` entry — the v6 pool
is advertised the way the v4 pool is (review round 2, F1). Then
`member-no-v6` measures what the POC mechanism costs: host1, inside
matred, pings the same v6 address and records a **measured 100%
fail** — the flush that moves a host in takes its v6 with it, the
ping's send errors count as transmitted packets, and nothing is
delivered. The dump's host1 neighbor table shows the same from the
other side: the member's lab v6 gateway sits `FAILED`, there being
no v6 left to resolve from. Every member host has no v6 at all for
the whole scene; no cell claims otherwise, and #58 has to decide
whether to keep it (below).

**VLAN to VLAN across the fabric.** host1 (matred, leaf1) reaches
host4's address in matblue (leaf2) at 0%: two VLAN subnets, each
advertised by its own leaf, route to each other through the spines
like any two routed subnets.

**VLAN to VLAN on one switch (scene C).** host1 in matpink reaches
host2 in matgreen at 0% — leaf1 routes between the two VLAN
interfaces' subnets exactly as it routes between any two connected
subnets. So what keeps two VLANs apart on one switch is not the
fabric and not the leaf: the VLANs are L2 domains, and a host in
both would need two interfaces or a bridge. Isolation, where it is
wanted, is a host-side or policy property, not something the VLAN
gives for free.

**Same-switch routed cells (scene B).** host1, inside matwhite's
VLAN (10.1.200.0/24), reaches host2's lab address (10.1.2.2) at 0%,
and back. No spine is involved: leaf1 routes between its own VLAN
interface's subnet and its router interface's connected subnet
(Ethernet12 holds 10.1.2.1/24 while host1 sits in the VLAN — the
dump's leaf1 route keys for both subnets show them). A leaf routes
between everything directly connected to it, VLAN or not.

## The fail path, demonstrated

A matrix that has never printed FAIL is a matrix nobody has seen
fail. `vn-matrix.sh --control` adds one cell aimed at 10.9.99.1, an
address no route in the lab reaches, and the run shows the fail path
end to end (from `matrix-evidence/control-run.txt`):

```
== the control cell: an address nothing routes to
  control-no-route       host5    10.9.99.1        fail     100%
== 21 cells measured, 2 not fully answered — a failure is data for the note, not a stopped run
  baseline verified: no VLAN keys, hosts on the lab addressing, ping answers
== MEASURED: the matrix ran; 2 cell(s) did not answer at 0% — the note records why
```

The 100% is the ping's own number, parsed from its output. The two
not-fully-answered cells are the control cell and `member-no-v6`,
the expected one. The exit code is still zero: the cell was measured,
the run went on, the hosts and networks came back, and the lab
verified at baseline. When the baseline does **not** verify, the run
fails loudly and names the recovery — `poc/README.md`, "Recover a
stranded switch": clear the VLAN keys, restart vlanmgrd, re-apply
the addressing (review round 2, F7). The ledger's `matrix-failpath`
row asserts the FAIL line is present in the run's output, and the
planted defect that makes a cell always pass is killed by it, so a
script that stopped recording failures would turn the row red.

## What the API cannot express (named, not forced)

- **An IPv6 VLAN interface.** The model carries one gateway prefix
  per network and `ValidateVirtualNetwork` keeps gateways inside
  10.0.0.0/8 (`poc/internal/model/vnet.go`), so a VLAN with an
  fd00:: gateway does not exist in this controller. Inside-VLAN v6
  cells are therefore not in the matrix — a model boundary, not a
  lab limitation. The v6 cells that do exist (the routed lab cell
  and the member's cost) are measured above.
- **The same VLAN across switches.** A Virtual Network lives on one
  Device (M4's non-goal: spanning leaves), so "member ↔ member, same
  VLAN, different switches" cannot be expressed by the API at all.
  The cells that measure the fabric's handling of a VLAN subnet are
  the routed ones: other hosts reaching the subnet, routed.
- **Two two-member VLANs on one leaf.** Two host-facing ports per
  leaf, so scene A puts one VLAN per leaf. Two one-member VLANs on
  one leaf are expressible, and scene C measures exactly that.
- **A tagged host VLAN interface.** The owner's brief says "VLANs
  configured on hosts"; this run reads that as the hosts' access
  ports plus host addressing — the mechanism the controller's write
  path has today. The write path adds members **untagged** only
  (`tagging_mode` is fixed in `applyStep`), so a host-side `eth1.<vid>`
  sub-interface behind a tagged member is not expressible either.
  The note's conclusion for #58 is therefore scoped to the untagged
  access-port mechanism; if #58 wants tagged host VLANs, the model
  and the driver need a tagging mode first (recorded in #58's
  design notes and the run's nextAsks).
- **A host in two VLANs.** No cell attempts it; the model gives a
  host one eth1 in the lab's wiring.

## What this means for #58

The host-side VLAN interface is the **only** missing piece for the
untagged mechanism on the routing side: routing across the fabric,
same-switch routing, and the gateway's answers all work the moment a
host has an address in the subnet. #58 (behind #60's Driver seam,
per the owner) needs to add the address and the pool route on the
host and put them back at delete — no switch-side or fabric-side
change.

What the POC mechanism costs is now measured, not assumed: the
flush that moves a host in takes its **v6 with it** (and the lab's
eth1 holds no link-local at baseline to begin with — measured). The
`member-no-v6` cell records the cost — a member with no v6 cannot
deliver a packet to any v6 address — and #58 has to decide whether
the host keeps its v6 across a move or takes the hit. The restore
path matters as much as the create: scene B shows a non-member on
the VLAN's own leaf is still reachable through the leaf's routing,
so a delete that restores the lab addressing must land cleanly for
those cells to keep working — which is why the run verifies every
scene host's global v4 and v6 with its pool route, not just a ping.
If #58 goes tagged instead, the model and driver gap above comes
first.

## Corrections to the earlier notes

None needed: `m4-vlan-check.md` question 2's prediction held for
VLAN interfaces exactly as measured here, now with the BGP entry
and the remote leaf's route table as the evidence, v4 and v6.
`vn-traffic.sh`'s routed check ("the fabric may not advertise the
prefix yet") is now measured: it advertises, from two leaves, at 0%
loss — the script's both-facts reporting (not a member, and routed
reach) stays as it is.

Two corrections to this run's own record, stated plainly. The first
version of the script printed a loss column built from a `sed`
default that never measured anything — every "0%" in the first runs
was the fallback, and the control row's "100%" was too. The review
caught it (round 1, F5); the column is now parsed from the ping's
own output, the verdict comes from the parsed loss, and the table
above is from a run with the fixed parser. Round 2 caught a v6
evidence claim the dump did not yet contain — the paragraph above
now cites the v6 route keys, routes and BGP entries the run captures
(F1) — and the silent fact that the flush takes a member's v6 with
it, which `member-no-v6` now measures (F3). The link-local question
the review raised was measured rather than assumed: the lab's eth1
holds no link-local at baseline, and bouncing the link to force one
wipes the v6 and the routes — so the baseline check compares global
addresses only, and the restore puts back exactly the lab's
addressing (F4).

## Running it

```sh
export SONIC_LAB=~/work/sonic-lab   # the lab checkout; lab-env.sh needs it
cd poc && make controller-up        # lab up, controller up
make vn-matrix                      # the scenes, the matrix, the teardown
```

An ordinary run writes its evidence to a scratch directory, so it
never rewrites a committed file. To record a run into the tree —
the run log beside the dumps it belongs to — run it directly and
tee:

```sh
./lab/vn-matrix.sh --record 2>&1 | tee ../doc/poc-notes/matrix-evidence/run.txt
```

The run removes leftovers through the controller first and **refuses
to start** when the controller holds a network on a scene leaf the
scene does not own; orphan VLAN keys it does wipe are printed with
the keys. It records each cell's measured loss, asserts the
non-members kept their lab addressing, and its exit code carries the
teardown's promise: zero only when the lab verifies back at baseline
(no `VLAN*` keys, every scene host on the lab addressing's global v4
and v6 with its pool route, the baseline ping answering). A failing
cell does not change the exit code; an unverified baseline fails
loudly and names the README's recovery steps.

One scheduling note, measured: `make lab-test` immediately after a
matrix run once saw its rate window open before the fabric fully
settled (`TestLabRates` wanted more than 160 kb/s of ping traffic
and saw the background only). Re-run a minute later, green. Give a
rate test a breath after a heavy scene; the matrix's own teardown
verification is not the thing that raced.