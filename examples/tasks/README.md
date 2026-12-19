# Provisioning
This example configuration showcases how provisioning works. 
Use it as a reference to see how the various provisioners can be used.
Note that you can run provisioning on newly-created as well as on existing vms.


**Example:**

The following example shows how provisioning works. 
The first command lists all running vms.
Provisioning is triggered via the second command.
**Note the "-K" at the end.**
This tells fbx to prompt for the sudo password.
Each task execution is marked by a ">" in the output.


```bash
ben@tron:~/rd/go/fbx$ fbx vm list
dev-one a7684eea0363    running
ben@tron:~/rd/go/fbx$ fbx vm provision dev-one ./examples/tasks/tasks.example.yaml -K
Guest sudo password: 
> "Confirm the guest is reachable" (become=false)
fbx-a7684eea0363
uid=1000(ben) gid=1000(ben) groups=1000(ben),27(sudo)
> "Enable ip forwarding on target vm" (become=true)
[sudo] password for ben: net.ipv4.ip_forward = 1
> "Download .bashrc from vm" (become=false)
   + Download guest "/home/ben/.bashrc" to host "/tmp" (recursive=false)
> "Upload .vimrc to vm" (become=false)
   + Copy host "/home/ben/.vimrc" to guest "/home/ben" (recursive=false)
```