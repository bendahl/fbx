# Development Sandbox Example
This folder contains a complete example showing the declarative creation and provioning of a vm.
To ease setup and cleanup, numbered bash scripts (00_ thru 99_) have been included for your convenience.
These scripts contain the commands that a user would typically execute to perform the required steps.


This is what each script does:

- **00_start_firecracker.sh:** Start the management daemon (you will be prompted for your password)
- **01_create.sh:** Create a new vm based on the configuration contained in `dev-vm.yaml`. Note that the local user's ssh pubkey is added via the command line and not in the configuration. 
- **02_provision.sh:** Execute vm provisioning based on the configuration `provisioner.yaml` and ask for the guest user's sudo password.
- **03_add_pubkey.sh:** Creates a new ssh key pair and adds the public key to your Github account using the gh client. The keypair is then uploaded to the VM. This is useful if you want to be able to properly work with your Github repos in your dev sandbox.
- **99_cleanup.sh:** Deletes the development sandbox and removes the newly-created ssh key from your Github account to ensure that a leaked key doesn't pose a permanent risk.


*INFO: The dev-sandbox user's password is set to "test". Use this if you need to become root (sudo) on the guest. In a production envrionment you would want to use a different password, however...*

## Changing the Guest VM Configuration
The guest's configuration can be altered by editing `dev-vm.yaml`. 
If you would like to change the username, simply change the `user:` parameter.
To set a more secure password, set `password:` to another value. 
The password should be provided as a bcrypt hash. 
Use `mkpasswd -m bcrypt` to create a password hash.
For more configuration options see the provided yaml file.