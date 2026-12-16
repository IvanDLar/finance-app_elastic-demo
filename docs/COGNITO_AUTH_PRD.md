# Coinleaf authentication PRD

## Initial authentication release

This section records the original invite-only rollout. The follow-ups below supersede the shared profile picker and file-based admission behavior on EC2.

### Objective

Give invited Coinleaf users a way to activate their account and recover access through an email inbox they control. Make the sign-in journey look like Coinleaf from the first screen through sign-out. The EC2 deployment remains an invite-only simulation for synthetic financial data.

Today the edge already requires an allowlisted, verified Cognito email. Some Cognito accounts use dummy addresses, so their owners cannot activate or recover them by email. The Cognito screens carry default styling. The app also presents two seeded demo profiles after sign-in. Those profiles represent shared simulation data and are independent of Cognito accounts.

## Scope

| User | Need | Release behavior |
| --- | --- | --- |
| Invited participant | Activate a new account | Open the invitation, sign in with the invited email and temporary password, and choose a permanent password before accessing the app. |
| Returning participant | Sign in and recover access | Use the same email on the branded Cognito screens. From sign-in, request a password reset code sent to the verified inbox and use it to choose a new password. |
| Person signed out or with an expired session | Find the next step | Protected page navigation leads to a Coinleaf sign-in page. Completing sign-in returns to the app. Signing out opens a Coinleaf confirmation page with a way back. |
| Administrator | Admit and remove users | Apply the private allowlist, issue and resend emailed invitations, and disable Cognito accounts. On removal, publish the reduced allowlist to clear outstanding proxy sessions. |
| Local developer | Use demo fixtures | Continue using the local profile picker without configuring AWS. |

Public registration, social login, MFA enrollment, self-service email changes, production financial data, and per-user access to the ledger are outside this release. The existing demo profile picker continues to select between shared synthetic datasets.

## Requirements and acceptance criteria

| ID | Requirement | Acceptance |
| --- | --- | --- |
| AUTH-01 | Keep the existing Cognito pool, email sign-in and administrator-controlled enrollment. Invite only addresses on the applied allowlist. | A fresh approved inbox receives an email with a temporary password, sets a permanent password at first sign-in and reaches the demo. The administrator can resend an expired invite. Public signup stays disabled. |
| AUTH-02 | Use email delivery to establish control of the mailbox. Keep Cognito's verified email claim and the allowlist as independent gateway requirements. | Use Cognito-generated temporary passwords delivered directly to the approved inbox. Operator tooling rejects reserved placeholder addresses for admission. A test account with an unverified or unapproved email receives no app session. |
| AUTH-03 | Support password recovery by verified email. | A previously activated test account receives a reset code. Incorrect or expired codes leave access unchanged. A successful reset permits a new sign-in with the new password. Recovery guidance stays on the sign-in journey. |
| AUTH-04 | Give users a consistent Coinleaf experience. | Coinleaf logo, purple primary action and readable typography appear on first-party pages and in Cognito's supported branding controls. First-party entry and sign-out render at mobile and desktop widths with semantic headings, keyboard navigation, visible focus and readable contrast. Sign-in, first-time password setup and reset carry the same style. |
| AUTH-05 | Preserve the existing trust boundaries. | OAuth authorization code with S256 PKCE and nonce, exact callback and logout destinations, verified-email allowlisting, and the secure HTTP-only same-site session cookie remain effective. Unauthenticated API and browser telemetry calls return 401 when same-origin checks pass. Protected pages and Next.js asset requests remain gated. Cross-origin writes and logout requests are rejected. |
| AUTH-06 | End sessions predictably. | Same-origin POST sign-out removes the proxy session and visits Cognito logout. A new protected navigation requires a fresh sign-in path. A disabled account cannot establish a fresh session. Publishing the revised allowlist rotates the proxy key and invalidates existing browser sessions. Between disable and publish, existing proxy sessions can remain valid through their configured 30-minute lifetime. |
| AUTH-07 | Retire dummy access without touching shared fixture data. | Operator can distinguish approved inboxes from placeholder Cognito users, remove dummy admissions, disable only identified dummy identities, and issue new invitations for real addresses. Existing approved identities and both seeded demo profiles remain usable. |
| AUTH-08 | Upgrade the existing EC2 deployment in place. | Terraform preview keeps the EC2 instance, root disk, Elastic IP and user pool. The operator can publish and revert using the existing release mechanism. Secrets, invitation codes and user email inventories are kept out of Git, app logs and browser telemetry. |

## Experience

- **Entry.** Unauthenticated page navigation goes to a Coinleaf page at the application origin. It has one primary sign-in action and tells the user to use the address from their invitation. The action starts the existing OAuth flow.
- **Credential screens.** Cognito handles passwords, password requirements, first-time setup and email reset codes. Configure its supported login branding with Coinleaf’s logo and visual palette. Use native browser and password-manager controls.
- **After authentication.** Land on the dashboard or shared demo profile picker. Make clear that a shared profile is a simulation persona. Switching personas leaves the signed-in Cognito account independent.
- **Sign-out.** Exit both browser and Cognito-hosted sessions and show a Coinleaf page with a sign-in link.
- **Issues.** Wrong passwords and recovery failures follow Cognito’s built-in behavior. The user can contact the person who invited them if the address is wrong, the inbox is unavailable or the temporary password expired. Keep recovery copy independent of account existence.

## Cutover

1. Review the Cognito account inventory privately. Confirm who owns each intended address. Keep a working approved administrator or operator test account available throughout the change.
2. Keep the current pool and client. Back up Terraform state and the approved-email file securely. Review the plan for any unexpected resource replacement before applying.
3. Remove dummy addresses from the allowlist, disable only explicitly identified dummy Cognito accounts and publish the allowlist. Issue fresh invitations to real inboxes instead of reassigning dummy identities or copying their credentials. Keep dummy identities disabled during the rollback window.
4. Verify the branded journey on desktop and mobile. Exercise real invitation delivery, permanent password setup, password reset, session expiration and sign-out with approved test inboxes. Confirm blocked access for a disabled account and an unapproved account. Verify that both demo profiles remain accessible to an admitted participant.
5. If the release fails, republish the previous application and branding configuration while retaining the reviewed allowlist and Cognito account status. Confirm the protected paths and sign-in flow after rollback.

## Release evidence

Record local gateway and invitation test results, a clean Terraform validation, the reviewed deployment plan, and a staging or deployed smoke test with a real mailbox. Capture pass or fail without recording recipients, temporary passwords, codes, OAuth parameters or cookies. An unverified live email journey remains an open release check.

Related AWS documentation covers [Cognito-managed branding](https://docs.aws.amazon.com/cognito/latest/developerguide/managed-login-branding.html), [admin-created accounts](https://docs.aws.amazon.com/cognito/latest/developerguide/how-to-create-user-accounts.html) and [email delivery](https://docs.aws.amazon.com/cognito/latest/developerguide/user-pool-email.html).


## Follow-up: signed-in profiles and admin test profiles

An invited participant should land on Home as their own verified Cognito email after sign-in. The Profile screen identifies the signed-in account using that email. On first use, Coinleaf creates a personal app profile with an empty dashboard. Later sign-ins reuse the same profile and data. Alex Morgan and Blair Chen remain seeded test profiles. Only the designated administrator can open either of them through **Profile → Test profiles**. The administrator always starts in their own profile and can exit test mode at any time.

| ID | Requirement | Acceptance |
| --- | --- | --- |
| PROF-01 | Open Home directly after Cognito sign-in. | A new or returning account loads its dashboard without a picker. Profile displays that account's verified email. Reloading or signing in again restores the personal profile. A stale browser selection never chooses a demo profile. |
| PROF-02 | Persist a personal identity. | Repeated and concurrent first use produces one app profile for the same Cognito issuer and subject. Existing profiles and ledgers retain their IDs. A matching email alone cannot claim an existing profile. |
| PROF-03 | Limit Alex and Blair to the designated administrator. | The only admin is the deployment-configured, verified address supplied for this release. Test profiles appear only within that account's Profile screen. Admin starts as themselves, explicitly opens a test profile, and can return to their own dashboard. Reload and fresh sign-in start in the personal account. |
| PROF-04 | Enforce profile access at the API. | An ordinary user cannot read or modify either test profile or another user's personal resources by changing an identifier, body, header or URL. The admin can assume only the two seeded test profiles. Existing membership-based shared-space access still applies. |
| PROF-05 | Preserve the simulation. | Existing test data stays under Alex and Blair. New personal profiles start empty. Local Compose keeps the mock picker. EC2 remains invite-only and supports an in-place update of the current database volumes. |
| PROF-06 | Keep user and test context clear. | Profile identifies the real signed-in email even when the administrator is testing. A visible test-mode indicator and exit action remain available while working in Alex or Blair. Loading and errors never send the participant to a demo profile or expose somebody else's UI state. |

Existing Cognito onboarding, recovery, sign-out, revocation, and branding continue to apply. The operator enables test-profile access privately for the single designated email. This release adds profile authorization at the gateway and retains the simulation's existing shared-space membership rules.


## Follow-up: Cognito-managed admission

Coinleaf admits an account from its existing invite-only Cognito pool when the account can complete sign-in and its email is verified. Creating and disabling users in the pool controls who can establish a new Coinleaf session. The deployment has no separate email roster.

| ID | Requirement | Acceptance |
| --- | --- | --- |
| ADM-01 | Use the existing Cognito pool as the source of admission. | An administrator can create or resend an invitation without a local file or deploy. A newly created eligible account signs in and opens its personal Home. Public signup stays disabled. |
| ADM-02 | Remove file-based admission throughout the release. | Terraform plans and publishes without the former local file. The EC2 staging archive and running proxy have no allowlist or bind mount. |
| ADM-03 | Preserve security and profile ownership. | The proxy validates the existing OAuth session and requires verified email. Ordinary accounts cannot access another personal profile or the seeded test profiles. A disabled account cannot establish a fresh session. An existing app session can persist for up to 30 minutes unless the cookie key is rotated. |
