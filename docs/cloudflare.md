# Cloudflare controls for the private SafeAI demo

**Status.** Proposal only. The planned hostname is `safeai-demo.merchantinfra.dev`. The private infrastructure repository owns its Terraform configuration for DNS, the named tunnel and the Access application. The demo is awaiting deployment. Check current zone rules and remaining quota before adding optional controls.

## Access and origin

1. Create an Access application for the entire demo hostname **before** publishing its named tunnel route. Allow only the confirmed reviewers' email addresses, select an approved identity provider that supports those reviewers, and use a short app session. Email one-time PIN is an option once configured. Enable **Protect with Access** so the tunnel connector validates the app token. [Access setup](https://developers.cloudflare.com/cloudflare-one/access-controls/applications/http-apps/self-hosted-public-app/) · [Email PIN](https://developers.cloudflare.com/cloudflare-one/integrations/identity-providers/one-time-pin/)
2. Point a host-installed `cloudflared` at the app's loopback listener. For a containerized connector, use the app's service name and container port on a shared private Docker network, keep the app port unpublished, and give the connector outbound connectivity. Keep application, database and administrative ports closed to public ingress. A private IPv4 subnet with NAT supports outbound connector traffic on TCP/UDP port `7844`. Verify OCI security lists, NSGs and the host firewall. Store the tunnel token as a host secret. [Compose networking](https://docs.docker.com/compose/how-tos/networking/) · [Tunnel firewall](https://developers.cloudflare.com/cloudflare-one/networks/connectors/cloudflare-tunnel/configure-tunnels/tunnel-with-firewall/) · [OCI NAT](https://docs.oracle.com/en-us/iaas/Content/Network/Tasks/NATgateway.htm) · [Tunnel token permissions](https://developers.cloudflare.com/cloudflare-one/networks/connectors/cloudflare-tunnel/configure-tunnels/remote-tunnel-permissions/)
3. Access establishes reviewer identity. The app owns its method restrictions, input validation and any resource limits. Use `CF-Connecting-IP` only as a logging or abuse signal on trusted tunnel ingress. Client-supplied `X-Forwarded-For` can contain untrusted values. If the app consumes reviewer identity, read it from a validated Access token. [Cloudflare request headers](https://developers.cloudflare.com/fundamentals/reference/http-headers/) · [Access token validation](https://developers.cloudflare.com/cloudflare-one/access-controls/applications/http-apps/self-hosted-public-app/#3-validate-the-access-token)

## Free-plan controls

| Control | Published Free allowance | Demo proposal |
| --- | --- | --- |
| [WAF custom rules](https://developers.cloudflare.com/waf/custom-rules/) | Five per zone. No regex or Log action. | One Block rule on the exact demo hostname for unsupported methods or paths outside the four approved routes. |
| [Managed rules](https://developers.cloudflare.com/waf/managed-rules/) | Cloudflare Free Managed Ruleset. Full Cloudflare Managed Ruleset and OWASP Core are paid. | Check whether the Free ruleset is present and review existing exceptions. |
| [Rate limiting](https://developers.cloudflare.com/waf/rate-limiting-rules/) | One rule per zone. Path and Verified Bot are the available match fields. IP counting with a 10-second counting period and a 10-second Block timeout. | Leave disabled unless the hello path is verified unique across the zone and the rule slot is available. |
| [Bot Fight Mode](https://developers.cloudflare.com/bots/get-started/bot-fight-mode/) | Free, domain-wide, with no custom WAF rule exceptions. | Preserve existing settings and test for challenges. A zone-wide toggle can interrupt other sites and API clients. |
| [Cache Rules](https://developers.cloudflare.com/cache/how-to/cache-rules/) | Ten per zone. | Set `Cache-Control: private, no-store` on demo responses and verify no existing rule overrides it. If needed, add a hostname-scoped Bypass cache rule. |

**Example WAF custom rule.** Replace the placeholder hostname, then use **Block**. Only GET and HEAD on the four exact app paths pass this rule. Access still covers the whole hostname. Keep origin method enforcement and verify that Cloudflare-managed sign-in and sign-out still work with the rule enabled before sharing the demo. [Rules language operators](https://developers.cloudflare.com/ruleset-engine/rules-language/operators/) · [Cloudflare-managed endpoints](https://developers.cloudflare.com/fundamentals/reference/cdn-cgi-endpoint/)

```text
http.host eq "demo.example.com"
and (
  not (http.request.method in {"GET" "HEAD"})
  or not (http.request.uri.path in {"/" "/healthz" "/readyz" "/api/v1/hello"})
)
```

**Optional rate limit.** Free has no hostname or method match in this phase. The path must be unique across every hostname in the zone before using this expression. Start by evaluating **20 requests per 10 seconds per IP**, with a **10-second Block**. If ordinary retries or a shared reviewer NAT can exceed that, test **40 per 10 seconds** or leave the limiter disabled. Both thresholds are proposals. Counters are scoped to Cloudflare data centers, and enforcement can lag by a few seconds. [Plan matrix](https://developers.cloudflare.com/waf/rate-limiting-rules/) · [Counting behavior](https://developers.cloudflare.com/waf/rate-limiting-rules/request-rate/)

```text
http.request.uri.path eq "/api/v1/hello"
```

## Verification and rollback

- Inventory DNS records, tunnel routes, Access applications and policies, WAF and cache rules, and Bot Fight Mode before changing anything. Check precedence, remaining quota and path uniqueness.
- Use a clean browser to test reviewer PIN login and the full demo. Check that anonymous requests and an unlisted test email cannot reach the UI, API or health endpoints. Confirm no public route reaches the origin directly. Review Access authentication logs. [Access logs](https://developers.cloudflare.com/cloudflare-one/insights/logs/dashboard-logs/access-authentication-logs/) · [OTP troubleshooting](https://developers.cloudflare.com/cloudflare-one/troubleshooting/access/)
- With an authenticated client, verify GET and HEAD work on all four paths. Confirm a disallowed method on an approved path and GET on an internal or unknown path are refused at the edge and never reach the app. Check repeated authenticated responses for `Cache-Control: private, no-store` and no cache hit. If the rate limiter is enabled, use a controlled burst to verify HTTP `429` and recovery after the timeout. Correlate app logs with sampled Free Security Events. [Cache status](https://developers.cloudflare.com/cache/concepts/cache-responses/) · [WAF availability](https://developers.cloudflare.com/waf/) · [Rate-limit response](https://developers.cloudflare.com/waf/rate-limiting-rules/parameters/)
- Disable a newly added edge rule if it interferes, then repeat the access checks. At closeout, withdraw the tunnel route and DNS record before removing Access, then revoke active sessions. Stop the connector if it is dedicated to this demo. [Session revocation](https://developers.cloudflare.com/cloudflare-one/access-controls/access-settings/session-management/)
