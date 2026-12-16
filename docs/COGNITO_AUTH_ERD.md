# Coinleaf authentication engineering design

Implements the [authentication PRD](COGNITO_AUTH_PRD.md) on the existing EC2 edge. The browser enters through Caddy. oauth2-proxy remains the OAuth client and session authority. The existing Cognito user pool owns email identities, password challenges and password recovery. The existing application services own the shared simulation data.

> The original release design below describes the deployed invite-only demo before the profile follow-up. The [account-profile design](#account-profile-follow-up) supersedes the original profile picker and the API access model on EC2.

## Data model

The diagram describes the logical entities across AWS, runtime configuration, browser state and PostgreSQL. Only `DEMO_PROFILE` is a SQL table. The other keys and links describe the systems that validate requests.

```mermaid
erDiagram
    COGNITO_USER_POOL ||--o{ COGNITO_IDENTITY : contains
    COGNITO_USER_POOL ||--o{ OAUTH_APP_CLIENT : configures
    COGNITO_IDENTITY |o..o| ALLOWLIST_ENTRY : matches_verified_email
    COGNITO_IDENTITY ||..o{ EDGE_SESSION : authenticates
    OAUTH_APP_CLIENT ||..o{ EDGE_SESSION : establishes_through_proxy
    DEMO_PROFILE ||..o{ BROWSER_PROFILE_CHOICE : selected_in

    COGNITO_USER_POOL {
        string user_pool_id PK
        string issuer
    }
    COGNITO_IDENTITY {
        string user_pool_id PK
        string sub PK
        string username
        string email
        boolean email_verified
        string user_status
        boolean enabled
    }
    OAUTH_APP_CLIENT {
        string client_id PK
        string user_pool_id FK
        string callback_url
        string logout_url
        string branding_version
    }
    ALLOWLIST_ENTRY {
        string normalized_email PK
    }
    EDGE_SESSION {
        string cookie_name
        timestamp expires_at
    }
    DEMO_PROFILE {
        uuid id PK
        string email UK
        string display_name
        string tier
        int recent_page_size
    }
    BROWSER_PROFILE_CHOICE {
        string local_storage_key
        uuid selected_profile_id
    }
```

- A Cognito identity is identified by its pool and immutable `sub`. Email is the application admission key. One normalized address corresponds to at most one allowlist entry. An approved address can be listed before AWS has an identity for it.
- The allowlist is a private operator-managed file deployed to oauth2-proxy. On OAuth callback the proxy validates Cognito's result and requires the verified email claim and allowlist match. The `EDGE_SESSION` entity represents proxy-owned protected browser state with a 30-minute expiration. The diagram does not require an application session table or specify cookie internals.
- `DEMO_PROFILE` is the existing users database's `users` row. `BROWSER_PROFILE_CHOICE` is the existing `coinleaf-demo-user` browser key. It merely selects a shared persona. There is no join from verified email or Cognito subject to the ledger. The two seeded profile rows and their transactions require no migration.

## Routes and trust boundaries

| Request | Edge behavior |
| --- | --- |
| `GET` and `HEAD` for `/sign-in`, `/signed-out`, `/auth-assets/auth.css`, and `/auth-assets/coinleaf-logo.png` | Serve exact files from a read-only static directory. No wildcard public directory, directory listing, Next.js dependency or browser script. Retain no-store and security headers and give the public static responses a restrictive content security policy. |
| `GET /oauth2/start` | Continue rewriting the redirect target to `/` and pass the request to oauth2-proxy. The branded sign-in button uses this route, which sets up OAuth state and the S256 PKCE challenge. |
| `GET /oauth2/callback` | Keep the exact registered callback. oauth2-proxy validates callback state, PKCE, Cognito issuer, client, nonce, and enrollment before writing `__Host-coinleaf`. |
| `POST /logout` | Require the exact application Origin. Internally call the proxy sign-out endpoint and use the configured Cognito logout URL. Cognito returns to the registered `/signed-out` page. The browser clears the current simulation persona through the existing app action. |
| `/api`, `/api/*` and `/v1/traces` | Require the proxy session. For requests that pass the Origin guard, return 401 when anonymous. Strip caller-provided identity or forwarding headers and keep the proxy cookie away from application and telemetry upstreams. |
| All other paths including `/` and `/_next/*` | Require the proxy session before forwarding. Replace the current anonymous → OAuth-start redirect with anonymous → `/sign-in`. The current browser API 401 handling reloads `/`, which then reaches this route. Proxy failure remains closed. |

The secure HTTP-only cookie, same-site setting, current 30-minute proxy session lifetime, origin guard, HTTP-to-HTTPS redirect and private service ports carry forward. Only the explicit public pages and their exact asset paths can bypass the session check. The static directory must contain public content exclusively. Direct OAuth error pages are still owned by the provider or proxy. They do not get app data or redirect authority.

## Branding and email lifecycle

Use the current Terraform AWS 5.100 provider and the existing classic Cognito hosted domain, with `managed_login_version = 1`. Attach `aws_cognito_user_pool_ui_customization` to the existing confidential app client. Depend on the domain configuration before setting the customization. Use the provider's supported CSS selectors for Coinleaf purple controls, light surfaces and readable focus, and an optimized PNG rendered from the existing logo. Keep the CSS below 3 KB and the PNG below 100 KB. The intermediate credential screens remain Cognito hosted, including password setup and recovery. [Cognito classic branding](https://docs.aws.amazon.com/cognito/latest/developerguide/managed-login-branding.html) and [Terraform resource](https://registry.terraform.io/providers/hashicorp/aws/5.100.0/docs/resources/cognito_user_pool_ui_customization).

Keep signup administrator-only. Administrator tooling admits explicitly approved deliverable addresses and calls `AdminCreateUser` without supplying a password or suppressing delivery. Cognito generates the temporary password, sends it to the same approved address marked verified in the AWS request, and requires a permanent replacement before issuing a usable session. The pre-set verification flag is an administrative assertion. Proof of inbox possession for these accounts is the successful use of the Cognito-generated temporary password delivered only by email. Keep the seven-day temporary password expiry and existing verified-email recovery policy. Do not use admin permanent-password or suppressed-message operations for this flow. Redirect the invitation link to the first-party `/sign-in` page. [Cognito invitation lifecycle](https://docs.aws.amazon.com/cognito/latest/developerguide/how-to-create-user-accounts.html) and [email settings](https://docs.aws.amazon.com/cognito/latest/developerguide/user-pool-email.html).

Validate email syntax first. Apply the reserved-domain policy to allowlist render, invite and resend. Reject reserved top-level domains `.example`, `.invalid`, `.localhost`, and `.test` and the domains `example.com`, `example.net`, and `example.org` including their subdomains. The sentinel used for empty rendered allowlists stays internal. Leave revoke able to target an explicitly named placeholder account with syntactically valid email, without requiring allowlist membership. Operators inventory accounts privately and use the exact Cognito username if a legacy record cannot be looked up by email. Keep placeholder accounts disabled during the rollback window. Avoid renaming or reusing them for new participants.

## Deployment

- Keep the existing state, AWS provider aliases, pool, app client, domain name, EC2 host, IP, disk and named volumes. Add `GetUICustomization` and `SetUICustomization` to the existing Cognito role statement scoped to the tagged pool. Use the console for inventory or grant `ListUsers` on the same pool to the operator performing private inventory.
- Publish the new public directory as tracked runtime files. Hash its contents in the Terraform release trigger and mount it read-only in Caddy. Apply the Cognito customization before publishing the first-party auth release. Adjust the installer readiness check to include `/sign-in`, the public CSS or logo, and `/signed-out`, while preserving the OAuth-start and anonymous API/telemetry checks.
- Correct the existing unconditional copy of untracked `observability/docker-metrics.yml` in `publish.sh`. Remove the extra copy. The tracked runtime archive already includes files under `observability/` when they are part of a release.
- Compare the Terraform plan with the deployed layout. The expected changes are an in-place Cognito configuration update, a classic branding resource and a new release. Stop if the pool, app client, domain, EC2 host, disk or IP would be replaced. The install still rotates the proxy secret, requiring browsers to sign in again.
- Roll back the public gateway and branding with the prior known-good tracked release and its Terraform configuration. Retain the reviewed allowlist and disabled status of confirmed dummy identities. Preserve state, data volumes and secret-handling practices.

## Development handoff

1. **Developer A** owns the first-party experience and EC2 runtime. Add `deploy/auth/sign-in.html`, `deploy/auth/signed-out.html`, `deploy/auth/auth.css`, and `deploy/auth/coinleaf-logo.png`. Mount the directory `./deploy/auth:/srv/coinleaf-auth:ro` in Caddy within `deploy/docker-compose.ec2.yml`. Map only the routes in the route table to those files. Use semantic HTML and existing Coinleaf colors. Own `deploy/Caddyfile`, `deploy/terraform/main.tf` for the runtime asset hashes and branding dependency, `deploy/terraform/publish.sh`, `deploy/terraform/install.sh`, and `tests/ec2_auth.sh`. Expose the optimized logo path to Developer B as the shared branding input. Extend the gateway test to mount the public directory, verify the sign-in redirect, pages and exact assets, and retain OAuth, Origin, proxy failure and negative API checks.
2. **Developer B** owns Cognito and the operator lifecycle. Use resource name `aws_cognito_user_pool_ui_customization.web` in `deploy/terraform/cognito.tf` for Developer A's release dependency. Use `filebase64("${path.module}/../auth/coinleaf-logo.png")` as the shared image and a classic customization stylesheet under `deploy/terraform/`. Own `deploy/terraform/cognito-iam.json`, `deploy/terraform/access.sh`, and `tests/test-cognito-access.sh`. Cover matching the applied allowlist, reserved addresses for admission, existing profile precedence, resend and disabling legacy placeholders in mocked tests. Inspect the actual role scope and keep generated passwords out of CLI arguments and output.
3. **Integration and QA** begin when both changes are present. Resolve the two cross-file dependencies as a single change, asset path from Developer A and Terraform resource name from Developer B. Run Terraform formatting and validation, shell syntax, the mocked access script and the Docker gateway smoke test. Verify visually at phone and desktop size, including keyboard focus. The operator runs the AWS acceptance below after deploying.

## Verification

| PRD | Local evidence | EC2 acceptance |
| --- | --- | --- |
| AUTH-01, AUTH-02, AUTH-07 | CLI doubles verify email-only invitations, applied allowlist checksum and no AWS invitation for a placeholder. Test revoke separately. | Confirm inbox delivery and permanent password setup, resend with a fresh invitation, rejection of accounts with missing verified-email or allowlist match, and no access for explicitly disabled dummy identities. |
| AUTH-03 | Validate verified-email account recovery configuration. | Request recovery using a test inbox. Check incorrect or expired code, successful reset and login only with the new password. |
| AUTH-04 | Check both pages, exact logo and stylesheet paths, visual appearance and keyboard traversal. | Verify that hosted login, password setup and reset display shared Coinleaf branding. |
| AUTH-05, AUTH-06 | Verify 302 to `/sign-in`, correct OAuth start, spoofed headers rejected as admission, 401 for private API and OTLP, 403 for cross-origin writes, cookie clearing and exact Cognito logout redirect. | Confirm dashboard after login, protected browser navigation after logout and expiration, prior sessions invalidated by republish, and authorized access to both shared profiles. |
| AUTH-08 | Terraform validate, deployment shell syntax and release packaging inputs. | Review Terraform plan, verify EC2, data volumes and pool IDs survive, and verify the release after health checks and rollback if needed. |

## Account-profile follow-up

The [follow-up PRD](COGNITO_AUTH_PRD.md#follow-up-signed-in-profiles-and-admin-test-profiles) keeps Cognito as the sign-in authority and makes the gateway responsible for the identity that owns app data. An authenticated visit opens Home using the account's own app profile. The admin can temporarily select a seeded profile from Profile. A fresh Home load always starts in the admin's personal profile.

### Identity and ownership model

```mermaid
erDiagram
    COGNITO_IDENTITY ||--o{ EDGE_SESSION : authenticates
    COGNITO_IDENTITY |o..o| APP_PROFILE : binds_by_issuer_and_subject
    APP_PROFILE ||--o{ PERSONAL_TRANSACTION : owns
    APP_PROFILE ||--o{ SHARED_SPACE_MEMBERSHIP : participates
    APP_PROFILE ||--o{ STORE_ORDER : places
    EDGE_SESSION ||..o{ EFFECTIVE_PROFILE_REQUEST : authorizes
    APP_PROFILE ||..o{ EFFECTIVE_PROFILE_REQUEST : acts_as

    COGNITO_IDENTITY {
        string issuer PK
        string subject PK
        string email
        boolean email_verified
    }
    EDGE_SESSION {
        string cookie_name
        timestamp expires_at
    }
    APP_PROFILE {
        uuid id PK
        string email UK
        string display_name
        string tier
        string identity_issuer "part of composite unique key"
        string identity_subject "part of composite unique key"
        int recent_page_size
    }
    PERSONAL_TRANSACTION {
        uuid id PK
        uuid user_id
    }
    SHARED_SPACE_MEMBERSHIP {
        uuid space_id
        uuid profile_id
    }
    STORE_ORDER {
        uuid id PK
        uuid user_id
    }
    EFFECTIVE_PROFILE_REQUEST {
        uuid personal_profile_id
        uuid effective_profile_id
    }
```

`APP_PROFILE` is the existing Users database `users` table. `(identity_issuer, identity_subject)` is one composite unique key. An existing seed or legacy row has both identity fields empty. Personal transaction, preference, shared-space and store records retain their existing profile UUIDs as ownership references. References across service databases are logical links. Shared-space membership is represented by the existing owner and member columns rather than a new membership table. The effective profile is recalculated for each request and has no table or new cookie.

Add the nullable identity columns and a unique index for populated key pairs in the Users startup migration and fresh-volume schema. The gateway calls a private Users endpoint with configured issuer, authenticated subject and normalized email. Resolve or insert atomically on the identity key and return the stable Users UUID. Set the address as the display name when provisioning. A verified email change for the same identity can update its displayed address subject to uniqueness. A conflicting email stops provisioning with a client-safe conflict without reassigning a pre-existing profile. Retries and concurrent first requests must succeed on the same identity and UUID. Keep existing app data and the Alex and Blair UUIDs intact.

### Edge and API contract

Caddy strips every untrusted incoming `X-Auth-Request-*` value. For authenticated API routes only, it uses `forward_auth` to copy `X-Auth-Request-User` and `X-Auth-Request-Email` from the successful oauth2-proxy check into the gateway request. Configure oauth2-proxy's `--set-xauthrequest=true`. The pinned generic OIDC provider supplies `sub` as the User value and the email claim as Email. The deprecated `--user-id-claim` override affects email handling and must be omitted. Preserve the existing pool, verified-email settings, origin checks and cookie behavior. The admission follow-up below supersedes the original allowlist design. The gateway and its claim headers stay on the private Compose network. Next.js and the telemetry collector have no need for identity headers. [Caddy authentication proxy](https://caddyserver.com/docs/caddyfile/directives/forward_auth) and [pinned OAuth2 implementation](https://github.com/oauth2-proxy/oauth2-proxy/blob/v7.15.6/providers/providers.go#L139-L158).

The EC2 Compose overlay sets `COINLEAF_COGNITO_ISSUER` on the gateway from the same deployment value used by oauth2-proxy. With that setting present, private API requests fail closed when the proxy identity is absent or malformed. With it absent in local Compose, the existing mock picker and local actor contract remain available. The verified-email guarantee relies on the pinned Cognito issuer and client configuration, including explicit verification on admitted admin-created identities. The pair of issuer and subject is the profile key. [OpenID Connect claim stability](https://openid.net/specs/openid-connect-core-1_0.html#ClaimStability) and [Cognito scope and claim behavior](https://docs.aws.amazon.com/cognito/latest/developerguide/cognito-user-pools-define-resource-servers.html).

| Surface | EC2 behavior |
| --- | --- |
| `GET /api/me` | Resolve the real account. Always return `{"profile": {"id": "...", "email": "...", "display_name": "...", "tier": "...", "created_at": "..."}, "test_profiles": []}`. Only the authorized admin gets the two seeded profiles in `test_profiles`, in the same profile shape. This endpoint always reports the personal profile regardless of the current test selection. Return `Cache-Control: no-store`. |
| `GET /api/users` | No general authenticated directory. Return only the signed-in profile for legacy callers. The app uses `/api/me` in Cognito mode. |
| Effective actor | The default is the personal profile. Accept at most one `X-Demo-User-ID` containing its UUID or, for the verified configured admin only, one existing seeded UUID. Every other selector fails, including attempts by the admin to become a different personal account. Derive downstream actor headers from the validated UUID. |
| Personal transactions | For list or create, enforce that any provided `user_id` matches the effective actor and send the trusted UUID upstream. For GET, PATCH or DELETE by transaction ID, forward the trusted actor header to Money in Cognito mode. Authorize with a single owner-qualified read or mutation against the personal transaction table. Return the same not-found response for missing and other profiles' resources. An authorized update cannot transfer ownership. |
| Shared spaces, comments, invitations and notifications | Pass the trusted effective actor to Money. Keep Money's membership and action checks. Resolve invite targets internally with exact email matching and preserve the separation between personal and seeded test accounts. The browser receives no participant directory. |
| Dashboard, insights, preferences and store | Apply the effective actor to queries, preferences, checkout, status, cancellation, orders and premium. Reject alternate owner or actor selectors. Public catalog data needs an authenticated API request on EC2 and has no profile ownership. |

Admin testing is configured with one normalized exact email in the gateway's `COINLEAF_ADMIN_EMAIL`. Read it from the operator's private root `.env` through the deploy publisher and EC2 Compose overlay. An empty value disables test access. Compare against the proxy-authenticated address on the server. Use the two fixed seeded profile IDs, never an email wildcard or a generic admin profile lookup. Keep the address out of checked-in artifacts and the client bundle.

Use a temporary, in-memory selection in the UI. Home initializes from `profile` and reads the available test choices from `test_profiles`. Profile keeps showing the authenticated email during testing. Entering or leaving test mode clears transient requests, selected data, dashboard and store state for the former profile before loading the next. Show the effective fixture and an exit action during testing. Ignore any old picker value in Cognito mode. Keep local mock selection and its persistence separate.

### Verification and release

| PRD | Verification |
| --- | --- |
| PROF-01, PROF-02 | Sign in with a fresh approved inbox and land on Home. Confirm the blank dashboard, display email, stable UUID on reload and sign-in, and one row after concurrent first requests. Check that a previously assigned email cannot adopt an older UUID. |
| PROF-03, PROF-06 | Start as the admin's real account, verify the settings are only in Profile, test both fixtures, return to the personal profile, and reload. Use a normal account and stale mock picker value to check that no test profiles appear. |
| PROF-04 | Test an unauthenticated request and spoofed proxy headers. Use two distinct eligible OIDC subjects with verified emails to exercise actor, transaction ID and owner substitution, including checkout and shared actions. Prove the admin cannot assume a third-party profile. Test that direct transaction access denies a non-owner without writing or deleting data. |
| PROF-05 | Run tests against an existing Users volume with both fixtures and against a fresh schema. Verify local picker and shared-spending regressions. Confirm that the EC2 gateway and domain contracts remain intact. |

Publish the client, edge and services together using the existing state and release target. Preserve both database volumes. Set the desired admin address in the private root `.env` before planned publication. For an admin-only settings change, explicitly replace `terraform_data.release` so the publisher installs the new configuration. Readiness checks use the internal gateway health route, which verifies service dependencies without selecting or provisioning a user.

Keep an authorization-aware gateway in front of databases after the first personal profiles are created. During an emergency rollback to an earlier gateway that has unrestricted caller-selected profiles, take public API traffic out of service before restoring it and keep traffic closed until profile authorization is restored.

### Development handoff

- Backend developer owns the Users schema and provisioning endpoint, authenticated gateway middleware and all effective-actor handling, including passing the actor to Money's personal resource routes. Keep the local API behavior.
- Client and edge developer owns Home/Profile rendering, scoped test selection, Next.js tests, Caddy's authenticated headers, EC2 Compose, publication and gateway smoke tests.
- Integration owner implements the Money owner-qualified resource operations and coordinates the cross-service contract. QA validates the original login and logout boundaries alongside the new personal and test-profile cases.


## Cognito-managed admission follow-up

This change removes the historical `ALLOWLIST_ENTRY` entity and its link to the Cognito identity. `COGNITO_IDENTITY` remains the admission authority. An administrator creates or disables users in the existing invite-only pool. The edge continues to validate the pool issuer and client, OAuth state, nonce, PKCE, and the verified-email claims. oauth2-proxy accepts any email domain from that authenticated provider. The app profile still binds to the pool issuer and subject. The admin's test-profile permission remains a separate server-side setting.

Terraform and the release publisher have no admission-file input. The EC2 proxy runs without the historical file mount. The invitation helper calls Cognito directly using the applied deployment's pool and profile outputs. Configure and deploy the new admission rule once. Subsequent invites and account disablement affect eligibility for new sessions through Cognito. Existing proxy cookies expire after their configured lifetime or when a release rotates the key.

Verify the proxy starts without an email file, allows a verified account from the configured issuer, rejects an unverified account, and rejects unauthenticated API requests. Verify the existing personal and test profile gates and the operator's invitation and revocation commands.
