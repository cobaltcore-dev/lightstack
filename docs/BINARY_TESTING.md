# Test a Lightstack release binary

Download the archive for your Linux architecture and its checksums file. Verify the archive with sha256sum --check --ignore-missing checksums-v0.7.0.txt (replace the version as needed), then extract it and enter the extracted directory.

The archive includes lightstack, lightstack-migrate, the migrations for PostgreSQL and SQLite, and a sample configuration. The raw binary downloads require these migrations and configuration separately.

For an isolated API test with SQLite:

1. Copy config/lightstack.yaml to config/testing.yaml.
2. In that file set state_path to an absolute writable directory, for example /home/me/lightstack-test/state. Keep the SQLite database outside this state directory, for example /home/me/lightstack-test/database/lightstack.db. Keep libvirt and networking in stub mode, with VXLAN disabled.
3. Set the secrets and database URL, then start the server from the extracted directory:

    export LIGHTSTACK_JWT_SECRET="$(openssl rand -base64 32)"
    export LIGHTSTACK_ADMIN_PASSWORD="$(openssl rand -base64 24)"
    export LIGHTSTACK_DB_URL="sqlite:///home/me/lightstack-test/database/lightstack.db"
    ./lightstack --version
    ./lightstack --config config/testing.yaml --migrations migrations

Use the configured admin password for OpenStack API or CLI authentication. The server applies pending migrations at startup. To inspect the schema separately, run ./lightstack-migrate status --config config/testing.yaml --migrations migrations.

For PostgreSQL, set LIGHTSTACK_DB_URL to your test PostgreSQL connection URL instead. Image and volume operations that normalize images require qemu-img; cloud-init ISO creation requires genisoimage. Real libvirt or network testing additionally requires the host setup documented in the repository.

This initial release bundle retains the existing numbered migrations. The proposed migration squash in PR #117 is a separate change and is not included.
