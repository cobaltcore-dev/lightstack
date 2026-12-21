#!/usr/bin/env bash
# Run only against the isolated, single-OSD ceph/demo integration fixture.
set -euo pipefail
rbd_cluster="${1:?pass the ceph/demo RGW container ID}"
test "$(docker inspect --format '{{index .Config.Labels "com.docker.compose.project"}}' "$rbd_cluster")" = lightstack-rgwtest
test "$(docker inspect --format '{{index .Config.Labels "com.docker.compose.service"}}' "$rbd_cluster")" = rgw

if ! docker exec "$rbd_cluster" ceph osd pool ls | grep -Fxq volumes; then
  docker exec "$rbd_cluster" ceph osd pool create volumes 8
fi
docker exec "$rbd_cluster" ceph config set mon mon_allow_pool_size_one true
docker exec "$rbd_cluster" ceph osd pool set volumes size 1 --yes-i-really-mean-it
docker exec "$rbd_cluster" ceph osd pool set volumes min_size 1
timeout 120 docker exec "$rbd_cluster" rbd pool init volumes

rbd_conf_dir=$(mktemp -d)
rbd_source_dir=$(mktemp -d)
rbd_runner=""
# shellcheck disable=SC2329 # Invoked by the EXIT trap.
cleanup_rbd() {
  if [[ -n "$rbd_runner" ]]; then docker rm -f "$rbd_runner" >/dev/null; fi
  rm -rf "$rbd_conf_dir" "$rbd_source_dir"
}
trap cleanup_rbd EXIT
docker cp "$rbd_cluster":/etc/ceph/. "$rbd_conf_dir"
test -s "$rbd_conf_dir/ceph.conf"
# The runner shares the cluster's network namespace, so ceph.conf's monitor (MON_IP 127.0.0.1)
# reaches it. podman-compose puts the cluster in a pod that shares nothing, and podman lets only a
# member of that pod join its namespace: join the pod as well there. Docker has no pods (the
# template fails).
rbd_net=(--network "container:$rbd_cluster")
rbd_pod=$(docker inspect --format '{{.Pod}}' "$rbd_cluster" 2>/dev/null || true)
if [[ -n "$rbd_pod" ]]; then rbd_net+=(--pod "$rbd_pod"); fi
rbd_runner=$(docker create "${rbd_net[@]}" -w /tmp/src \
  -e GOFLAGS=-buildvcs=false -e LIGHTSTACK_TEST_CEPH_CONF=/etc/ceph/ceph.conf \
  golang:1.27.3 bash -c '
    set -euo pipefail
    apt-get update -qq
    apt-get install -y -qq --no-install-recommends librados-dev librbd-dev
    go test -race -v -tags ceph,quincy -run "^TestRBDLifecycleLive$" -count=1 ./pkg/storage | tee /tmp/rbd-live.log
    grep -Fq -- "--- PASS: TestRBDLifecycleLive " /tmp/rbd-live.log
  ')
mkdir "$rbd_source_dir/src"
COPYFILE_DISABLE=1 tar --no-xattrs --exclude=.git --exclude=.tools --exclude=bin --exclude=dist -cf - . | tar --no-xattrs -xf - -C "$rbd_source_dir/src"
docker cp "$rbd_source_dir/src" "$rbd_runner":/tmp
docker cp "$rbd_conf_dir"/. "$rbd_runner":/etc/ceph
docker start -a "$rbd_runner"
exit "$(docker wait "$rbd_runner")"
