# Security Policy

The maintainers take the security of **CB-Spider** (along with its companion multi-cloud orchestrator, **CB-Tumblebug**), its CSP driver interfaces, and credential handling seriously. We appreciate responsible disclosure from security researchers and users.

## Supported Versions

Security fixes are released for the latest published release line and the `master` branch. Users running older versions are encouraged to upgrade to the latest release on [CB-Spider Releases](https://github.com/cloud-barista/cb-spider/releases) (and [CB-Tumblebug Releases](https://github.com/cloud-barista/cb-tumblebug/releases)).

| Version | Supported |
| ------- | --------- |
| Latest minor release (see Releases) | :white_check_mark: |
| `master` branch (active development) | :white_check_mark: |
| Older releases | :x: |

## Reporting a Vulnerability

**Please do not report security vulnerabilities through public GitHub issues, pull requests, or discussions.**

### Preferred Channel: GitHub Private Vulnerability Reporting

Report vulnerabilities privately through GitHub Security Advisories:

- **CB-Spider**: https://github.com/cloud-barista/cb-spider/security/advisories/new
- **CB-Tumblebug**: https://github.com/cloud-barista/cb-tumblebug/security/advisories/new

### Alternative Channel: Email

If you are unable to use GitHub Security Advisories, contact the maintainers privately at:

- **Contact**: `contact-to-cloud-barista@googlegroups.com` (please mark the subject with `[SECURITY] CB-Spider`)

### What to Include in Your Report

To help us reproduce and resolve the issue quickly, please include:

- A clear description of the vulnerability and potential impact
- Affected component and version(s) (e.g., CB-Spider REST/gRPC API, specific CSP cloud driver, connection/credential manager, S3/Object Storage gateway)
- Step-by-step reproduction instructions, proof-of-concept request/payload, or logs (with any personal credentials redacted)
- Suggested remediation or mitigations, if known

## Response and Disclosure Timeline

We follow a coordinated vulnerability disclosure process aligned with CNCF security practices:

1. **Acknowledgment**: A maintainer will acknowledge receipt of your report within **3 business days**.
2. **Triage and Confirmation**: We will investigate, attempt to reproduce, and confirm severity within **7 business days**.
3. **Fix and Release**: For confirmed vulnerabilities, we will develop a fix, prepare a security release, and coordinate a CVE (via GitHub Security Advisories) when applicable.
4. **Coordinated Disclosure**: We follow a **90-day coordinated disclosure timeline** from initial report (or earlier by mutual agreement once a patched release is published).

## Security Bulletins

Published security advisories and release notes are announced through:

- [GitHub Security Advisories](https://github.com/cloud-barista/cb-spider/security/advisories)
- [GitHub Releases](https://github.com/cloud-barista/cb-spider/releases)

## Operational Security Best Practices

When running CB-Spider in shared or production environments:

- **Protect CSP credentials**: Never commit cloud provider credentials, API keys, or private keys to version control, and restrict access to credential registration endpoints.
- **Secure API endpoints**: Enable authentication and TLS when exposing CB-Spider REST/gRPC endpoints outside a trusted private network or cluster.
- **Out of scope**: Outages or vulnerabilities originating exclusively inside third-party CSP APIs or SDKs without a CB-Spider vulnerability, or misconfigurations where local development defaults are exposed to the public internet without access controls.
