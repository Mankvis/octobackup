# Separate Source Accounts and Storage Targets

Git platforms can act as both backup sources and mirror destinations (for example, backing up from a primary GitHub account to a secondary GitHub account or a self-hosted Gitea instance). We decided to model **Source Account** and **Storage Target** as independent entities with separate credentials rather than sharing a single unified account pool.

## Considered Options

- **Unified account pool**: Let users register a Git account once and pick it as either a source or a destination. Rejected because a source should remain strictly read-only to minimize blast radius and account-suspension risk, whereas a Git mirror destination requires repository creation and push permissions; sharing one token blurs this security boundary.

## Consequences

- Creating a Git mirror destination on the Storage Targets page always prompts for its own write-capable token (even if the user already has a different account on the same platform under Accounts).
- Task-to-target binding is owned exclusively by Backup Tasks; the Storage Targets page manages target definitions and connectivity only.
