# Security Policy

## Reporting a Vulnerability

If you discover a security vulnerability in AradGate (such as authentication bypass, SQL injection, path traversal, privilege escalation, or key leakage), please **do not** open a public issue with exploit details.

Instead, report it privately via GitHub Security Advisories on this repository so we can verify and ship a fix before public disclosure.

## Production Deployment Hardening

1. **Keep `/data` private**: `/data/master.key`, `/data/keys/privatekey.pem`, and `/data/aradgate.db` contain sensitive secrets and hashes. Keep host permissions restricted (`0600` / `0700`) and never commit them to Git.
2. **Use HTTPS in public deployments**: Place AradGate behind a reverse proxy (Caddy / Nginx / Traefik) with TLS, set `ARADGATE_COOKIE_SECURE=true`, and set `ARADGATE_TRUST_PROXY=true` **only** when the proxy overwrites `X-Forwarded-For` / `X-Forwarded-Proto`.
3. **Restrict Docker socket exposure**: Only mount `/var/run/docker.sock` for the AradGate container itself; never expose the Docker daemon over unauthenticated TCP.
4. **Least-privilege API tokens**: When creating tokens for automation or AI agents, grant only the minimal scopes required (e.g. `gm:read` or `ops:pvf`) and set an expiration date.
5. **Never rotate or expose `privatekey.pem`**: Only `publickey.pem` is public. Keep `privatekey.pem` strictly on the server.
