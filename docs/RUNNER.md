# Self-hosted runner (HOME-12)

CT 117 `gh-runner` on eiyan2 (4 cores, 4 GiB cap, nesting for Docker).
Each repo in `services/runner/repos.txt` gets a systemd unit
`gh-runner@<owner>__<repo>` that runs **one job in a fresh container**
(`docker run --rm`, `--ephemeral`) and starts a new one when it ends.

- The runner dials out to GitHub. No inbound port, no public hostname.
- Jobs get the CT's Docker socket (for `services:`, Testcontainers and
  `docker build`). That makes a job root on CT 117, so the CT holds nothing
  worth stealing: no long-lived GitHub token.
- The long-lived token (`GH_RUNNER_PAT`) stays on the Proxmox host. A host
  timer swaps it for 1-hour registration tokens and pushes those into the CT.
- A personal GitHub account has no account-wide runners, so each repo
  registers its own (one line in `repos.txt` each).

## Set it up

1. **Make the GitHub token.** GitHub → Settings → Developer settings →
   Fine-grained tokens → Generate. Resource owner: eiyanproject. Repository
   access: only the repos in `repos.txt`. Permissions: **Administration: Read
   and write** (that's what minting registration tokens needs), nothing else.
   Expiry: your choice; note the date.
2. **Store it on the host:**
   ```bash
   read -rs PAT && printf 'GH_RUNNER_PAT=%s\n' "$PAT" >> /etc/homelab/secrets.env && unset PAT
   chmod 600 /etc/homelab/secrets.env
   ```
3. **Create the CT, configure it, start the token timer:**
   ```bash
   scripts/tofu.sh --yes                       # CT 117 (and 118)
   scripts/ansible.sh runner --yes             # Docker, the image, the units
   scripts/runner-token.sh --install-timer --yes
   ```
4. **Check:** GitHub → eiyanproject/homelab → Settings → Actions → Runners
   shows `runner-eiyanproject__homelab` Idle. Then run the CI on it: set the
   repository variable `RUNS_ON` to `["self-hosted","homelab"]` (Settings →
   Secrets and variables → Actions → Variables) and start **CI** by hand.
5. Guest metrics (CPU, memory, disk) show in monitoring on their own: the PVE
   metric server covers every guest.

## Adding a repo

Add `owner/name` to `services/runner/repos.txt`, give the token access to it,
commit, then `scripts/ansible.sh runner --yes` and `scripts/runner-token.sh --yes`.

## Updating the runner

GitHub stops sending jobs to a runner that falls too far behind, so the runner
updates itself in place when a release comes out. To bake a new version into
the image: change `RUNNER_VERSION`/`RUNNER_SHA256` in
`services/runner/Dockerfile` and `github_runner_version` in the role defaults,
then `scripts/ansible.sh runner --yes`.
