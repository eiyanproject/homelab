# Import report

The plan did not run. Fix the errors below in imported-20261211170120.tf, then run this again.

```
[31m│[0m [0m  on imported-20261211170120.tf line 1504, in resource "proxmox_virtual_environment_container" "ct_115":
[31m│[0m [0m1504:     entrypoint = [4m""[0m[0m
[31m│[0m [0m
[31m╵[0m[0m
[31m╷[0m[0m
[31m│[0m [0m[1m[31mError: [0m[0m[1mexpected units to be in the range (1 - 500000), got 0[0m
[31m│[0m [0m
[31m│[0m [0m[0m  with proxmox_virtual_environment_container.ct_104,
[31m│[0m [0m  on imported-20261211170120.tf line 1565, in resource "proxmox_virtual_environment_container" "ct_104":
[31m│[0m [0m1565:     units        = [4m0[0m[0m
[31m│[0m [0m
[31m╵[0m[0m
[31m╷[0m[0m
[31m│[0m [0m[1m[31mError: [0m[0m[1minvalid value for entrypoint (Disallow Invalid Characters)[0m
[31m│[0m [0m
[31m│[0m [0m[0m  with proxmox_virtual_environment_container.ct_104,
[31m│[0m [0m  on imported-20261211170120.tf line 1583, in resource "proxmox_virtual_environment_container" "ct_104":
[31m│[0m [0m1583:     entrypoint = [4m""[0m[0m
[31m│[0m [0m
[31m╵[0m[0m
[31m╷[0m[0m
[31m│[0m [0m[1m[31mError: [0m[0m[1minvalid value for entrypoint (Disallow Invalid Characters)[0m
[31m│[0m [0m
[31m│[0m [0m[0m  with proxmox_virtual_environment_container.ct_203,
[31m│[0m [0m  on imported-20261211170120.tf line 1649, in resource "proxmox_virtual_environment_container" "ct_203":
[31m│[0m [0m1649:     entrypoint = [4m""[0m[0m
[31m│[0m [0m
[31m╵[0m[0m
[31m╷[0m[0m
[31m│[0m [0m[1m[31mError: [0m[0m[1minvalid value for affinity (must contain numbers or number ranges separated by ',')[0m
[31m│[0m [0m
[31m│[0m [0m[0m  with proxmox_virtual_environment_vm.vm_101,
[31m│[0m [0m  on imported-20261211170120.tf line 1739, in resource "proxmox_virtual_environment_vm" "vm_101":
[31m│[0m [0m1739:     affinity     = [4m""[0m[0m
[31m│[0m [0m
[31m╵[0m[0m
[31m╷[0m[0m
[31m│[0m [0m[1m[31mError: [0m[0m[1mexpected units to be in the range (1 - 262144), got 0[0m
[31m│[0m [0m
[31m│[0m [0m[0m  with proxmox_virtual_environment_vm.vm_101,
[31m│[0m [0m  on imported-20261211170120.tf line 1748, in resource "proxmox_virtual_environment_vm" "vm_101":
[31m│[0m [0m1748:     units        = [4m0[0m[0m
[31m│[0m [0m
[31m╵[0m[0m
[31m╷[0m[0m
[31m│[0m [0m[1m[31mError: [0m[0m[1mexpected file_format to be one of ["qcow2" "raw" "vmdk"], got [0m
[31m│[0m [0m
[31m│[0m [0m[0m  with proxmox_virtual_environment_vm.vm_101,
[31m│[0m [0m  on imported-20261211170120.tf line 1774, in resource "proxmox_virtual_environment_vm" "vm_101":
[31m│[0m [0m1774:     file_format       = [4m""[0m[0m
[31m│[0m [0m
[31m╵[0m[0m
[31m╷[0m[0m
[31m│[0m [0m[1m[31mError: [0m[0m[1mexpected hugepages to be one of ["1024" "2" "any"], got [0m
[31m│[0m [0m
[31m│[0m [0m[0m  with proxmox_virtual_environment_vm.vm_101,
[31m│[0m [0m  on imported-20261211170120.tf line 1789, in resource "proxmox_virtual_environment_vm" "vm_101":
[31m│[0m [0m1789:     hugepages      = [4m""[0m[0m
[31m│[0m [0m
[31m╵[0m[0m
```
