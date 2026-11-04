#!/usr/bin/env bash
# Prove that a PersistentVolumeClaim in this cluster is backed by Proxmox storage.
#
# The claim is not "a StorageClass exists" -- that is a line in `kubectl get sc`. The claim is that
# bytes written by a pod land on the Proxmox pool, survive the pod, and that the lab can see them from
# the host. Each check below exists because a weaker version of it passed while the storage did not
# work at all:
#
#   0  a StorageClass with no running provisioner binds nothing (and a provisioner with no NFS mount
#      helper on the nodes leaves pods in ContainerCreating with `exit status 32`).
#   1-3 a PVC that binds is not a volume that mounts; the pod has to run and read back what it wrote.
#   4  the only proof that this is PROXMOX storage is the file appearing under /srv/k8s on the host.
#   5  a volume that loses its data when the pod goes away is not persistent, whatever the PVC says.
#   6  Retain has to mean the directory is still there after the claim is gone.
#
# It cleans up after itself, including the released PV and its directory, so it can run repeatedly.
set -uo pipefail

REPO="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
export KUBECONFIG="${KUBECONFIG:-/root/kube/existing-cluster.conf}"
SC="${SC:-proxmox-nfs}"
PROVISIONER_NS=nfs-provisioner
SHARE="${SHARE:-/srv/k8s}"
SUFFIX="$(date +%s)"
NS="vdc-storage-proof-$SUFFIX"
CLAIM=proof
TMP="$(mktemp -d)"

pass=0; fail=0
ok()   { printf '  PASS  %s\n' "$1"; pass=$((pass+1)); }
bad()  { printf '  FAIL  %s\n' "$1"; fail=$((fail+1)); }
step() { printf '\n=== %s ===\n' "$1"; }

pvc_volume() { kubectl -n "$NS" get pvc "$CLAIM" -o jsonpath='{.spec.volumeName}' 2>/dev/null; }

# drill_pvs prints the PVs whose claim lives in this drill's namespace, one per line.
# The newline in the template matters: without it kubectl concatenates every name into one word,
# so `kubectl delete pv` is handed a name that does not exist and deletes nothing, silently. That is
# what left volumes registered after earlier runs and made step 7 report a leftover.
drill_pvs() {
  kubectl get pv -o jsonpath="{range .items[?(@.spec.claimRef.namespace==\"$NS\")]}{.metadata.name}{\"\n\"}{end}" 2>/dev/null
}

# delete_drill_pvs removes the drill's PVs and does not assume the provisioner will finish the job.
# A Retain PV whose backing directory is already gone can sit in Released with the pv-protection
# finalizer and never disappear; stripping the finalizer is what makes the drill repeatable.
delete_drill_pvs() {
  local pv
  for pv in $(drill_pvs); do
    kubectl delete pv "$pv" --wait=false >/dev/null 2>&1
  done
  for _ in $(seq 1 15); do
    [ -z "$(drill_pvs)" ] && return 0
    sleep 2
  done
  for pv in $(drill_pvs); do
    kubectl patch pv "$pv" -p '{"metadata":{"finalizers":null}}' --type=merge >/dev/null 2>&1
    kubectl delete pv "$pv" --wait=false >/dev/null 2>&1
  done
}

cleanup() {
  # The pod first, for the same reason step 6 does it in that order: a mounted claim cannot be deleted.
  kubectl -n "$NS" delete pod writer --wait=false >/dev/null 2>&1
  sleep 2
  delete_drill_pvs
  kubectl delete ns "$NS" --wait=false >/dev/null 2>&1
  rm -rf "$SHARE/$NS"-* 2>/dev/null
  rm -rf "$TMP"
}
trap cleanup EXIT

step "0. the class, and something able to satisfy it"
kubectl get storageclass "$SC" -o jsonpath='{.metadata.name} default={.metadata.annotations.storageclass\.kubernetes\.io/is-default-class}{"\n"}' 2>/dev/null | sed 's/^/        /'
kubectl get storageclass "$SC" >/dev/null 2>&1 && ok "StorageClass $SC exists" || bad "StorageClass $SC is missing"
[ "$(kubectl get storageclass "$SC" -o jsonpath='{.metadata.annotations.storageclass\.kubernetes\.io/is-default-class}' 2>/dev/null)" = "true" ] \
  && ok "it is the default class (new claims without a class land here)" \
  || bad "it is not the default class"
ready=$(kubectl -n "$PROVISIONER_NS" get deploy -o jsonpath='{.items[*].status.readyReplicas}' 2>/dev/null)
[ -n "$ready" ] && [ "$ready" -ge 1 ] && ok "the provisioner has $ready ready replica(s)" || bad "no ready provisioner replica"
if [ -d "$SHARE" ]; then ok "the host share $SHARE exists"; else bad "the host share $SHARE is missing"; fi

step "1-3. a claim binds, a pod mounts it, and the pod reads back what it wrote"
cat > "$TMP/claim.yaml" <<YAML
apiVersion: v1
kind: Namespace
metadata:
  name: $NS
---
apiVersion: v1
kind: PersistentVolumeClaim
metadata:
  name: $CLAIM
  namespace: $NS
spec:
  accessModes: ["ReadWriteOnce"]
  storageClassName: $SC
  resources:
    requests:
      storage: 1Mi
---
apiVersion: v1
kind: Pod
metadata:
  name: writer
  namespace: $NS
spec:
  restartPolicy: Never
  containers:
    - name: writer
      image: busybox:1.36
      command: ["sh", "-c"]
      args:
        - |
          # Write only if the file is not already there. That is what makes the restart check in step 5
          # mean something: a pod that overwrites its own marker would "pass" even on a volume that
          # lost everything, because the file would simply be recreated with a fresh timestamp.
          if [ ! -f /data/proof.txt ]; then
            printf 'written by a pod on %s at %s\n' "\$(hostname)" "\$(date -Is)" > /data/proof.txt
          fi
          cat /data/proof.txt
          sleep 3600
      volumeMounts:
        - name: data
          mountPath: /data
  volumes:
    - name: data
      persistentVolumeClaim:
        claimName: $CLAIM
YAML
kubectl apply -f "$TMP/claim.yaml" >/dev/null 2>&1
for _ in $(seq 1 20); do
  [ "$(kubectl -n "$NS" get pvc "$CLAIM" -o jsonpath='{.status.phase}' 2>/dev/null)" = "Bound" ] && break
  sleep 3
done
[ "$(kubectl -n "$NS" get pvc "$CLAIM" -o jsonpath='{.status.phase}' 2>/dev/null)" = "Bound" ] \
  && ok "the claim is Bound ($(pvc_volume))" || bad "the claim never bound"
for _ in $(seq 1 20); do
  [ "$(kubectl -n "$NS" get pod writer -o jsonpath='{.status.phase}' 2>/dev/null)" = "Running" ] && break
  sleep 3
done
[ "$(kubectl -n "$NS" get pod writer -o jsonpath='{.status.phase}' 2>/dev/null)" = "Running" ] \
  && ok "the pod is Running with the volume mounted" || bad "the pod never started: $(kubectl -n "$NS" describe pod writer 2>/dev/null | grep -A3 'Warning' | head -5)"
wrote=$(kubectl -n "$NS" exec writer -- cat /data/proof.txt 2>/dev/null)
[ -n "$wrote" ] && ok "the pod reads back: ${wrote%%$'\n'*}" || bad "the pod cannot read what it wrote"
# The size the pod sees is the size of the Proxmox dataset, not a per-claim quota: that is worth
# showing, because it is how you tell an NFS-backed claim from a locally-provisioned one.
printf '        pod sees: %s\n' "$(kubectl -n "$NS" exec writer -- df -h /data 2>/dev/null | tail -1)"

step "4. the bytes are on the Proxmox pool (the only proof that counts)"
dir=$(ls -d "$SHARE/$NS-$CLAIM-pvc-"* 2>/dev/null | head -1)
if [ -n "$dir" ]; then ok "the provisioner made $dir on the host"; else bad "no directory appeared under $SHARE"; fi
if [ -n "$dir" ] && grep -q "written by a pod" "$dir/proof.txt" 2>/dev/null; then
  ok "the pod's file is on the Proxmox pool: $(cat "$dir/proof.txt")"
else
  bad "the pod's file is not under $SHARE"
fi

step "5. it is persistent: the pod can die and the data survives"
kubectl -n "$NS" delete pod writer --wait=true >/dev/null 2>&1
kubectl -n "$NS" apply -f "$TMP/claim.yaml" >/dev/null 2>&1   # recreates the pod, not the claim
for _ in $(seq 1 20); do
  [ "$(kubectl -n "$NS" get pod writer -o jsonpath='{.status.phase}' 2>/dev/null)" = "Running" ] && break
  sleep 3
done
again=$(kubectl -n "$NS" exec writer -- cat /data/proof.txt 2>/dev/null)
[ "$again" = "$wrote" ] && ok "the new pod sees the same file ($again)" || bad "the data did not survive a pod restart (before='$wrote' after='$again')"

step "6. Retain means the directory outlives the claim"
# The pod has to go first. A claim that is still mounted by a pod carries the pvc-protection
# finalizer, so deleting it leaves it Terminating and the check below would wait forever for a phase
# change that cannot happen while the pod is alive.
kubectl -n "$NS" delete pod writer --wait=true >/dev/null 2>&1
kubectl -n "$NS" delete pvc "$CLAIM" --wait=false >/dev/null 2>&1
pv="$(kubectl get pv -o jsonpath="{range .items[?(@.spec.claimRef.namespace==\"$NS\")]}{.metadata.name}{end}" 2>/dev/null)"
for _ in $(seq 1 20); do
  [ "$(kubectl get pv "$pv" -o jsonpath='{.status.phase}' 2>/dev/null)" = "Released" ] && break
  sleep 3
done
phase=$(kubectl get pv "$pv" -o jsonpath='{.status.phase}' 2>/dev/null)
[ "$phase" = "Released" ] && ok "the volume is Released, not deleted" || bad "the volume is '$phase', expected Released"
[ -n "$dir" ] && [ -f "$dir/proof.txt" ] && ok "the data is still on the pool until someone deletes it" || bad "the directory disappeared with the claim"

step "6b. every Ready worker can mount it"
# "The prep pod is Running" is not the same claim as "the node can mount this share": the pod proves
# the package is installed, not that the kubelet can use it. Measured before this step existed: w1
# reported nfs-common installed and no NFS volume had ever been mounted there, while docs/storage.md
# said all three nodes mount these volumes. So pin a pod to each Ready worker and make it write.
for node in $(kubectl get nodes -l '!node-role.kubernetes.io/control-plane' -o jsonpath='{range .items[*]}{.metadata.name} {.status.conditions[?(@.type=="Ready")].status}{"\n"}{end}' 2>/dev/null | awk '$2=="True"{print $1}'); do
  cat > "$TMP/node-$node.yaml" <<YAML
apiVersion: v1
kind: PersistentVolumeClaim
metadata:
  name: proof-$node
  namespace: $NS
spec:
  accessModes: ["ReadWriteOnce"]
  storageClassName: $SC
  resources:
    requests:
      storage: 1Mi
---
apiVersion: v1
kind: Pod
metadata:
  name: writer-$node
  namespace: $NS
spec:
  restartPolicy: Never
  # Pinned, because the point is which NODE mounts it.
  nodeSelector:
    kubernetes.io/hostname: $node
  containers:
    - name: writer
      image: busybox:1.36
      command: ["sh", "-c"]
      args:
        - |
          if [ ! -f /data/node.txt ]; then hostname > /data/node.txt; fi
          cat /data/node.txt
          sleep 120
      volumeMounts:
        - name: data
          mountPath: /data
  volumes:
    - name: data
      persistentVolumeClaim:
        claimName: proof-$node
YAML
  kubectl apply -f "$TMP/node-$node.yaml" >/dev/null 2>&1
  for _ in $(seq 1 20); do
    [ "$(kubectl -n "$NS" get pod "writer-$node" -o jsonpath='{.status.phase}' 2>/dev/null)" = "Running" ] && break
    sleep 3
  done
  phase=$(kubectl -n "$NS" get pod "writer-$node" -o jsonpath='{.status.phase}' 2>/dev/null)
  if [ "$phase" != "Running" ]; then
    bad "$node cannot mount the share (pod is '$phase': $(kubectl -n "$NS" describe pod "writer-$node" 2>/dev/null | grep -iE 'failed|warning' | tail -1 | tr -s ' '))"
    continue
  fi
  who=$(kubectl -n "$NS" exec "writer-$node" -- cat /data/node.txt 2>/dev/null | tr -d '\n')
  ndir=$(ls -d "$SHARE/$NS-proof-$node-pvc-"* 2>/dev/null | head -1)
  if [ -n "$ndir" ] && grep -q "$who" "$ndir/node.txt" 2>/dev/null; then
    ok "$node mounts it, and its write is on the pool (pod on $who)"
  else
    bad "$node mounted it but its write is not under $SHARE"
  fi
done

step "7. cleanup (the drill is repeatable, so it takes its own volume away)"
# The pods first: the workers from step 6b hold their claims, so deleting the namespace alone leaves
# PVCs stuck on pvc-protection and their PVs never reach Released.
for p in $(kubectl -n "$NS" get pods -o jsonpath='{.items[*].metadata.name}' 2>/dev/null); do
  kubectl -n "$NS" delete pod "$p" --wait=false >/dev/null 2>&1
done
delete_drill_pvs
kubectl delete ns "$NS" --wait=false >/dev/null 2>&1
# Every claim this drill made, not only the first one: step 6b creates one per worker.
rm -rf "$SHARE/$NS"-* 2>/dev/null
rm -rf "$dir" 2>/dev/null
# The check is scoped to this drill's namespace. A plain `kubectl get pv | grep $NS` counts volumes
# from earlier runs as leftovers of this one, which is how a stale PV from an old drill could fail a
# run whose own cleanup was complete.
[ -z "$(drill_pvs)" ] && ok "no volume from this drill remains" || bad "a volume from this drill is still registered ($(drill_pvs | tr '\n' ' '))"
[ -d "$dir" ] && bad "the directory is still on the pool" || ok "the directory is gone from the pool"
printf '        pool now: %s\n' "$(zfs list -o used,avail lab-ssd/k8s-volumes 2>/dev/null | tail -1)"

echo
printf 'proxmox-backed storage: %d passed, %d failed\n' "$pass" "$fail"
[ "$fail" -eq 0 ] || exit 1
