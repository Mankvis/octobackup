# Octobackup

Octobackup automates safe, low-impact backups of Git repositories and related assets from code hosting platforms to durable destinations.

## Language

**Source Account**:
A read-only identity on a code hosting platform from which Octobackup discovers and pulls repositories.
_Avoid_: Source, backup account, credential

**Storage Target**:
An independent destination where backed-up repository data is replicated, holding its own write-capable credentials separate from any **Source Account**.
_Avoid_: Destination, remote, sink, target account

**Backup Task**:
A configured plan that pairs a **Source Account**, a repository selection, chosen asset types, and one or more **Storage Targets**.
_Avoid_: Job, sync rule, source config

**Local Canonical Store**:
The built-in local bare-repository store that always receives every **Backup Task** first before replication to any **Storage Target**.
_Avoid_: Local target, cache directory

**Backup Run**:
A single scheduled or manually triggered execution across configured **Backup Tasks**, recording duration, per-repository outcome counts, and any failure diagnostics.
_Avoid_: Job execution, batch, sync run

**Backed-Up Repository**:
An individual Git repository tracked in the **Local Canonical Store**, including its latest sync status, per-repository failure details, archive status, and local recovery path.
_Avoid_: Repo asset, mirror folder

