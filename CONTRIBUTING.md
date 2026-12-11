# Contributing Guide

Welcome to CB-Spider! We're absolutely thrilled to have you here. If you're interested in contributing to this repository and becoming a part of our wonderful community, we encourage you to take a look at our [Contributing Guide](https://github.com/cloud-barista/docs/blob/master/CONTRIBUTING.md) and adhere to our [Code of Conduct](./CODE_OF_CONDUCT.md).

## Licensing & Developer Certificate of Origin (DCO)

- All contributions to CB-Spider are licensed under the [Apache License 2.0](./LICENSE).
- Please sign off your commits using the [Developer Certificate of Origin (DCO)](https://developercertificate.org/) by passing `-s` to `git commit`:

  ```bash
  git commit -s -m "Your concise English commit title"
  ```

- Never commit cloud provider credentials, API keys, or private SSH keys. For security issues, please follow [SECURITY.md](./SECURITY.md) instead of opening a public issue.

## Continuous integration

Pull requests to `master` report `CI Quality Gate`, including documentation-only changes.
The workflow checks formatting on changed Go lines and selects builds conservatively from the
changed files. Go lint is initially advisory and does not block a pull request.

For details on CI checks, independent policy workflows, and image delivery, see the
[CI/CD Workflow Guide](https://github.com/cloud-barista/cb-spider/wiki/CI-CD-Workflow-Guide).
