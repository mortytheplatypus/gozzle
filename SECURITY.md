# Security policy

## Reporting a vulnerability

Please report it privately through
[GitHub's private vulnerability reporting](https://github.com/mortytheplatypus/gozzle/security/advisories/new), not in a
public issue. Include the version, how gozzle is set up, and the steps to reproduce it.

Fixes go into the latest release. Older releases are not patched.

## What to expect from gozzle

- Gozzle has no login. Anyone who can reach its port can read every container's logs, so that alone is not a vulnerability.
  The [README](README.md#security) shows how to put a login in front of it.
- Ways around the limits it does set are vulnerabilities. Examples: a website reading logs through a visitor's browser, a
  request that makes gozzle do more in Docker than list containers and read their logs, or log text that runs as code in
  the page.
