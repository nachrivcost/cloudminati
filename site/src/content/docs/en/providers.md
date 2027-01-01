---
title: Add a cloud provider
description: Developer guide to adding a new cloud to Cloudminati from the template and the conformance suite.
section: develop
order: 1
alt: proveedores
---

## Before you start

Cloudminati ships with AWS and GCP. Adding another cloud (Azure, OCI…) means writing a **provider**: a Go package that translates that cloud's APIs into the common resource model. Providers are compiled into the binary, so adding one requires rebuilding and publishing a release.

The core only knows the `provider.Provider` interface (`internal/core/provider`) and each provider's descriptor; it never imports a concrete provider. The distribution's list of providers lives in `providers/all`.

## The interface

| Method | What it does |
|---|---|
| `Descriptor()` | Static declaration: id, name, resource types, new normalized types and audit event mapping. No I/O. |
| `ValidateAccess` | Checks the identity and makes one cheap read per service. Failures go in the report, not as an error. |
| `ListScopes` | Returns the collection scopes: region by collector, plus the global ones (`provider.Global`). |
| `Collect` | Emits the already normalized resources of one scope. An error marks the scope as failed. |
| `FetchAuditEvents` | Returns audit events from a cursor, or `provider.ErrNotSupported` if the provider has no audit source. |

The core also detects these optional capabilities:

- `Discoverer`: lists the accounts of an organization to onboard them in bulk.
- `Registries`: recognizes the cloud's image registries and gives pull credentials with the account's read-only access.
- `Mailbox`: reads the reports agents leave in a bucket of the account.
- `Workloads`: describes which images or runtimes each serverless resource runs.
- `ProductCataloger`: translates the cloud's product names to the version catalog; the conformance suite checks it when present.

There are three complete examples in the repository: `providers/synthetic` (the shortest, no cloud), `providers/aws` (SDK clients behind interfaces) and `providers/gcp` (fake HTTP server in the tests).

## Steps

1. **Copy the template.** Go ignores directories that start with `_`, so the template is not part of `./...` or the binary:

   ```sh
   cp -r providers/_template providers/<id>
   ```

2. **Rename it:** change `package template` to `package <id>` in every file and set `ID` and the name in `template.go`. The `ID` uses lowercase letters and digits.
3. **Replace every `TODO`:**
   - `api.go`: the `API` interface with the real SDK calls, `client()` to build the client from the connection (`account.Params` and `account.Credential`) and `wrap()` to classify its errors.
   - `template.go`: the resource types and the `collectors` table.
   - `collect.go`: one collector per service that normalizes each object to `provider.Resource`.
   - `template_test.go`: replace `fakeAPI` with recorded real responses.
4. **Pass the suite.** The test already calls `conformance.Run` with a test account; each failure says which rule is broken and how to fix it:

   ```sh
   go test ./providers/<id>/
   ```

5. **Register the provider** in `providers/all/all.go`: its import and one line in `Providers()`:

   ```go
   <id>.New(<id>.Config{}),
   ```

6. **Connections.** Connection onboarding still knows providers by name, so the line from step 5 is not enough to create a connection. Add the provider's credential modes to `modes` (`internal/connections/connections.go`), the validation of a new credential to `checkCredential`, and the form to `web/src/pages/Connections.tsx` and `web/src/components/AddAccount.tsx`.

`providers/all/template_test.go` checks on every `go test ./...` that a copy of the template builds with that one line and passes the suite, so the template does not fall behind.

## Conformance suite rules

The suite lives in `internal/core/provider/conformance`. Without `Options.Account` it only checks the descriptor; with a test account (fake, recorded or lab) it also runs the provider.

### Descriptor

- `ID` in lowercase letters and digits, non-empty `Name` and at least one resource type.
- Each type is named `<id>.<service>.<kind>`, uses a normalized type from the catalog (`provider.BuiltinNormalizedTypes`) or one registered in `NormalizedTypes` with its Spanish label, and has a regional or global `Placement`.
- `TrackedFields` is not empty, uses `snake_case` and has no duplicates. They are resource fields (`name`, `state`, `tags`, `ips`, `fqdns`, `version`) or `Attributes` keys. `FieldChangeKinds` can only name tracked fields.
- **Reconstruction:** each type declares `Reconstruction` (creation and deletion events, with their `EventMapping`, and `Extract`) or `NoReconstructionReason`. `Extract` reads the stored event (`Raw`) and returns the resources it creates or deletes, which may be several. The core pairs creation and deletion by `NativeID` or ARN, and so rebuilds resources that lived between two syncs. Examples: `providers/aws/reconstruct.go` and `providers/gcp/reconstruct.go`. With `Options.ReconstructionSamples` the suite runs `Extract` on real events.

### Execution

- `ValidateAccess` passes every check with the test account, and `ListScopes` returns scopes with region and collector, without duplicates.
- Each emitted resource has a declared type, a non-empty `NativeID` unique in the account, a region consistent with its scope (a regional type collected in a global scope carries its own region), a version with `Raw` and `Ecosystem`, valid IPs marked public or private, and lowercase FQDNs without a trailing dot.
- **Stability:** two consecutive collections of the same account return the same `NativeID`s and the same tracked fields. Otherwise every sync would record changes and deletions that never happened.
- **A failed scope never looks empty:** an unknown collector returns an error, `Collect` with a cancelled context returns an error, and the error from `emit` is returned (with `%w`) without calling `emit` again. If a failed scope looked empty, its resources would be taken as deleted.
- `FetchAuditEvents` returns `ErrNotSupported` or events with a unique `EventID`, account, time, name, an author classified with its `RawType`, and `ResourceRefs` if the event is mapped.

## Conventions learned from AWS and GCP

- **Errors:** wrap rate limits with `provider.ErrThrottled` (the core retries with backoff) and rejected credentials or permissions with `provider.ErrNoAccess` (the account is marked without access). Any other error only marks the scope.
- **Partial reads:** if the API reports unreachable zones or locations (`missingZones` in GKE, `unreachable` in Cloud Run), the scope fails or they are retried separately. Never return what was read as if it were everything.
- **Disabled API:** a service whose API is not enabled is treated as empty, but only after checking the exact error reason (on GCP, `SERVICE_DISABLED` referring to the project itself), not any 403.
- **Context:** check `ctx.Err()` between pages if the client does not. Some clients do not pass it to their requests, such as the GCP Compute REST clients in List and AggregatedList.
- **Identifiers:** `NativeID` is the provider's stable id, not the name if names can be reused. If there is no id, use a unique and stable key (for Cloud SQL, `project:name`).
- **Attributes:** keep only what helps search or history. Tracking a volatile field (counters, timestamps) produces false changes, and the suite only catches it if it changes between the test's two reads.
- **Read-only:** the provider never modifies anything in the cloud. Document the minimum permissions it needs, with their official source.

## Current limits

Credential modes, their validation and the UI forms live in the core and the web application (step 6). A new provider builds and collects with the line in `providers/all`, but you cannot create a connection for it without those changes.
