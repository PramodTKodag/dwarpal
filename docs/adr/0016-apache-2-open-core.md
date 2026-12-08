# 0016. Apache-2.0, open core

- Status: accepted
- Date: 2026-12-08

## Decision

- Dwarpal's core is licensed under Apache-2.0: ingest, learn, replay, export and the deny list.
- Possible later paid features live in a separate add-on and never gate core safety features:
  - A web review UI.
  - SSO and roles.
  - Auto-PRs.
  - Notifications.
  - Compliance reports.
  - A hosted service.
  - Support.
- The repository stays private until week 4 of the build, then goes public.

## Consequences

- Companies can adopt Dwarpal without license friction, and the license includes a patent grant.
- Forks by larger vendors are possible. The bet is on execution and trust.

## Alternatives rejected

- **AGPL-3.0:** many companies ban it.
- **MIT:** no patent grant.
- **BSL or other source-available licenses:** not open source, and invites forks.
