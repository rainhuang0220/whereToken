# Trusted release signing

Existing downloads retain their original status. This workflow requires both
platforms to pass before it publishes a new stable patch. Neither enrollment
has been verified for this repository. Keep the signing change on a review
branch until the maintainer can complete the setup. Never paste credentials,
certificates or identity documents into chat, issues, source or CI logs.

## Preview without accounts

A pull request changing the release workflow, packaging config or release
scripts runs the preview. Once the workflow is on the default branch, use
Actions → release → Run workflow to repeat it. Manual runs always preview,
even if a tag is selected. No environment, signing credentials, Azure OIDC
token or release write permission is needed. The preview builds version
0.0.0, checks the six archives and four Linux packages, and repacks both
architectures for macOS and Windows. It discards the resulting files.

The offline gate tests use synthetic inputs and mocked services. Run them on
Linux or macOS from the repository root with Python 3 and PowerShell 7.

```sh
python3 -B -m unittest discover -s scripts/release -v
pwsh -NoProfile -File scripts/release/test_windows.ps1
```

A preview cannot verify account eligibility, CA trust, live notarization,
Azure permissions or successful publication. Keep independent reviewers for
the first live run.

## Protect the release boundary first

1. Protect main and the `v*` tag namespace with rulesets. Restrict tag
   creation to release maintainers and block deletion or movement. Require
   review of both workflow copies, scripts and build inputs. The workflow
   checks ancestry and accepts stable `v0.7.x` tags only.
2. Pre-create three GitHub environments named `macos-signing`,
   `windows-signing` and `release`. Allow deployment from protected release
   **tags** only (selected tags pattern `v0.7.*`, no branches), require
   reviewers and prevent self-review. Review the workflow at the exact
   tagged commit before granting access. Only use disposable GitHub-hosted
   runners. Do not put these secrets at repository or organization scope.
3. Configure both signers below before tagging. The packaging job receives
   no signing material. Only Windows can mint an OIDC token. Only the final
   release job can write repository contents.

## Apple identity and macOS

[Enroll in the Apple Developer Program](https://developer.apple.com/programs/enroll/)
using an Apple Account with two-factor authentication. Individuals need
their legal name, age of majority and identity verification. Organizations
need an authorized representative, a legal entity, a public website, a work
email and generally a D‑U‑N‑S number. Complete any requested ID verification,
agreements and membership payment directly with Apple.

Have the Account Holder create a
[Developer ID Application certificate](https://developer.apple.com/help/account/certificates/create-developer-id-certificates)
for distribution outside the Mac App Store. Export the identity and private
key as a password-protected P12. Use a dedicated
[App Store Connect team API key](https://developer.apple.com/documentation/appstoreconnectapi/creating-api-keys-for-app-store-connect-api)
authorized for notarization. Set the variable `MACOS_TEAM_ID` to the
10-character Apple team identifier. In **macos-signing** set these secrets.

| Secret | Value |
| --- | --- |
| `MACOS_SIGN_P12` | Base64 of the encrypted Developer ID Application P12 |
| `MACOS_SIGN_PASSWORD` | Export password |
| `MACOS_NOTARY_KEY` | Base64 of the private App Store Connect P8 |
| `MACOS_NOTARY_KEY_ID` | Team API key ID |
| `MACOS_NOTARY_ISSUER_ID` | Issuer UUID for the team API key |

Base64 is an encoding. Protect encoded and original values equally. Use
secure offline storage and rotate or revoke compromised credentials.

The signing step imports one matching identity into a temporary keychain,
applies hardened runtime and a secure timestamp to both CLI binaries,
deletes the keychain and submits a ZIP to Apple with `notarytool`. Temporary
files have owner-only permissions and are removed when the step exits.
Publication requires Accepted plus a valid signature, team, identifier and
online ticket check on each executable extracted from the finished tarballs.
Apple [does not support stapling standalone executables](https://developer.apple.com/documentation/security/customizing-the-notarization-workflow).
Gatekeeper may need network access on first launch.

## Microsoft identity and Windows

Check the current [Azure Artifact Signing eligibility and identity requirements](https://learn.microsoft.com/azure/artifact-signing/quickstart)
before purchasing anything. Public Trust currently accepts individuals only
in the United States and Canada. The Individual billing account's legal name
and address must match government ID. Eligible organizations are in the US,
Canada, EU, UK, Australia, New Zealand, Japan, South Korea, Singapore,
Switzerland, Norway or Israel. Complete legal entity, address, contact and
document verification requested by Microsoft in the Azure portal. A person
with the Identity Verifier role handles validation. A certificate can expose
the verified publisher's legal name. If ineligible, keep the gate closed
until another publicly trusted provider is separately reviewed and integrated.
Private Trust, test profiles and self-signed certificates are unsuitable.

1. Register Microsoft.CodeSigning in the subscription. Create an Artifact
   Signing account, complete identity validation and create a **Public Trust**
   certificate profile. Confirm its exact X.500 subject as Windows displays
   it. Plan for identity renewal. The service manages the private keys.
2. Create a dedicated Entra app and service principal. [Federate GitHub OIDC](https://docs.github.com/en/actions/how-tos/secure-your-work/security-harden-deployments/oidc-in-azure)
   with issuer `https://token.actions.githubusercontent.com`, audience
   `api://AzureADTokenExchange` and the exact environment subject for this
   repository (default `repo:rainhuang0220/whereToken:environment:windows-signing`).
   Check the effective subject if the organization customizes OIDC claims.
   Use no client secret. Grant only
   [Artifact Signing Certificate Profile Signer](https://learn.microsoft.com/azure/artifact-signing/tutorial-assign-roles)
   at the chosen certificate profile scope.
3. In **windows-signing** configure the following environment variables.

| Variable | Value |
| --- | --- |
| `AZURE_CLIENT_ID`, `AZURE_TENANT_ID`, `AZURE_SUBSCRIPTION_ID` | Application, tenant and subscription GUIDs |
| `SIGNING_ENDPOINT` | Account's regional HTTPS endpoint without a trailing slash |
| `SIGNING_ACCOUNT`, `SIGNING_PROFILE` | Exact resource names |
| `WINDOWS_SIGNER_SUBJECT` | Exact Windows signer certificate Subject including all fields, order, case and punctuation |

The [Microsoft signing action](https://github.com/Azure/artifact-signing-action)
signs only the two EXEs, using SHA‑256 and the Microsoft RFC 3161 timestamp
service. [SignTool](https://learn.microsoft.com/windows/win32/seccrypto/signtool)
and Get-AuthenticodeSignature verify the final ZIP payloads, chain,
timestamp and publisher. Any warning or mismatch stops publication.
Authenticode does not guarantee SmartScreen reputation.

## Failure and recovery

If either environment is incomplete, approval is withheld, or a signing or
verification job fails, the release cannot publish. Re-run after correcting
configuration or temporary connectivity. Build artifacts expire after one
day. Re-run the entire workflow if they expire. A source fix requires a
fresh reviewed commit and a new tag.

The final job checks immutable artifact IDs and SHA‑256 digests, regenerates
`checksums.txt`, and creates a new draft only if no release or draft exists
for the tag. It verifies all eleven uploaded asset digests and the tag commit
before publishing. If interrupted, inspect the draft manually. Retries
will refuse to overwrite it. Preserve published releases and their tags.
Use a fresh patch for a correction. Linux packages retain SHA‑256 integrity
checks and have no platform signing step here.
