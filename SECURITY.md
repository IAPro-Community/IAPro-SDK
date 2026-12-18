# Security policy

IAPro-SDK is pre-alpha and intended for pinned internal consumption; it is not
yet a supported public release.

## Reporting a vulnerability

Please report suspected vulnerabilities privately through GitHub's private
vulnerability reporting / security advisories for this repository when
available. Do not open a public issue with exploit details, credentials, or
private logs. If private reporting is unavailable, open a minimal public issue
asking for a private channel, without technical details of the flaw.

## Scope notes

- The SDK proposes and validates; the host authorizes and executes. Flag
  metadata (including approval-bypass flags) is not authorization.
- Consumers should pin an immutable commit SHA until a versioned release
  policy exists, and review the changelog before updating the pin.
