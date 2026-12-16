# Coinleaf authentication engineering design

Implements the [authentication PRD](COGNITO_AUTH_PRD.md) on the existing EC2 edge. The browser enters through Caddy. oauth2-proxy remains the OAuth client and session authority. The existing Cognito user pool owns email identities, password challenges and password recovery. The existing application services own the shared simulation data.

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
