# M4 scenario against the lab (2026-12-07T04:17:52Z)

Controller: make controller-up against the 2-hosts-per-leaf lab, -poll 3s.
Lab: healthy (two consecutive lab-test runs passed with zero new exceptions).

## 1. Before: leaf1 holds no VLAN; hosts on their lab addresses
  CONFIG_DB: 
  INTERFACE|Ethernet8|fd00:0:1:1::1/64
  INTERFACE|Ethernet8|10.1.1.1/24
  INTERFACE|Ethernet8
  baseline ping host1->host3: rtt min/avg/max/mdev = 1.091/1.091/1.091/0.000 ms

## 2. POST /api/v1/virtual-networks — create blue (members leaf1 Ethernet8+Ethernet12, gateway 10.1.100.1/24, vlan_id 0)
stored: blue vlan 2 | took 4 addresses
plan:
   remove-address Ethernet12
   remove-address Ethernet12
   remove-address Ethernet8
   remove-address Ethernet8
   create-vlan 
   add-member Ethernet12
   add-member Ethernet8
   add-gateway 10.1.100.1/24

## 3. POST /api/v1/virtual-networks/blue/apply (paced, ~8s)
removed: False | results: [('remove-address', True), ('remove-address', True), ('remove-address', True), ('remove-address', True), ('create-vlan', True), ('add-member', True), ('add-member', True), ('add-gateway', True)] | status: applied | diffs: None

## 4. GET /api/v1/virtual-networks/blue — after a poll
status: applied | diffs: [] | plan pending: False

## 5. leaf1 after the apply
  CONFIG_DB: VLAN_INTERFACE|Vlan2|10.1.100.1/24
  CONFIG_DB: VLAN_MEMBER|Vlan2|Ethernet12
  CONFIG_DB: VLAN_INTERFACE|Vlan2
  CONFIG_DB: VLAN|Vlan2
  CONFIG_DB: VLAN_MEMBER|Vlan2|Ethernet8
  APPL_DB:   VLAN_MEMBER_TABLE:Vlan2:Ethernet8
  APPL_DB:   VLAN_TABLE:Vlan2
  APPL_DB:   VLAN_MEMBER_TABLE:Vlan2:Ethernet12
  kernel:       inet 10.1.100.1/24 brd 10.1.100.255 scope global Vlan2
  bridge Eth8: Ethernet8         2 PVID Egress Untagged
  bridge Eth12: Ethernet12        2 PVID Egress Untagged
  

## 6. Readdress the hosts into the VN (as the lab check did)
  host1 -> 10.1.100.2/24 via 10.1.100.1
  host2 -> 10.1.100.3/24 via 10.1.100.1

## 7. Reachability
  host1->host2 (L2 in the VN): 3 packets transmitted, 3 received, 0% packet loss, time 2040ms
  host1->host2 (L2 in the VN): rtt min/avg/max/mdev = 0.251/0.314/0.386/0.055 ms
  host3->host2 (routed, other leaf): 3 packets transmitted, 3 received, 0% packet loss, time 2008ms
  host3->host2 (routed, other leaf): rtt min/avg/max/mdev = 1.076/1.230/1.396/0.130 ms
  host2->host1: 3 packets transmitted, 3 received, 0% packet loss, time 2081ms
  host2->host1: rtt min/avg/max/mdev = 0.182/0.330/0.547/0.156 ms

## 8. DELETE /api/v1/virtual-networks/blue — the delete plan
plan:
   remove-gateway 10.1.100.1/24
   remove-member Ethernet12
   remove-member Ethernet8
   delete-vlan 
   restore-address Ethernet12
   restore-address Ethernet12
   restore-address Ethernet8
   restore-address Ethernet8

## 9. POST apply — removes it
removed: True | all ok: True

## 10. Restore the hosts, then the lab
  host1 back on 10.1.1.2/24
  host2 back on 10.1.2.2/24
  baseline ping host1->host3: rtt min/avg/max/mdev = 0.617/1.272/1.927/0.655 ms

## 11. leaf1 after: no VLAN keys, addresses back
  CONFIG_DB VLAN: 
  APPL_DB VLAN:   
  INTERFACE|Ethernet8|fd00:0:1:1::1/64
  INTERFACE|Ethernet8|10.1.1.1/24
  INTERFACE|Ethernet8
  kernel Eth8:     inet 10.1.1.1/24 brd 10.1.1.255 scope global Ethernet8
  API list: {
  API list:   "virtual_networks": []
  API list: }
  vlanmgrd exceptions (was 2293 before the scenario): 2293
