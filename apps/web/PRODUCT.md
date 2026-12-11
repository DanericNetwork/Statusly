# Statusly: product notes

Read this before writing UI copy, page titles, empty states or marketing text.

## Who it is for

* **Self-hosters** who run their own servers and services and want to know when one goes down.
* **Small teams** (a handful of people, one company or club) who share one Statusly and tell their users about outages.

They are technical enough to run `docker compose` on a server, but they don't want to babysit a monitoring stack.

## What it does

Statusly watches websites, servers and services, alerts the right people when something goes down, and shows the state on public status pages.

* **Monitors** check HTTP(S), TCP ports, ping, DNS records and push heartbeats, and record uptime and response times.
* **Agents** run checks from other machines and networks, keep checking while the main server is unreachable, and report server metrics and Docker containers.
* **Notifications** go out by email, webhooks, chat apps and web push.
* **Status pages** show the public what is up, with incidents and planned maintenance.

## Positioning

A modern, self-hosted alternative to Uptime Kuma: one server, one `docker compose` stack, Postgres for all data, set up from the browser. Clean, fast and calm, in Dutch, English and German.

Don't name Uptime Kuma or any other product in the UI. The comparison is for us, not for copy.

## What copy may claim

* Only what ships. Name a feature in copy only once it works in the release that carries the copy. The list above is the plan, not a promise.
* Self-hosted: the data stays on the owner's server. Statusly itself sends nothing anywhere else.
* No tracking: only strictly necessary cookies (session, CSRF, language), so no cookie banner.
* Free and open source, once the licence is published.

## What copy must not claim

* Uptime guarantees, SLAs or "never miss an outage". Statusly reports what its checks see; it can miss things.
* Certifications or compliance (GDPR-certified, ISO, SOC 2). Hosting in the EU with GDPR in mind is fine to say; "compliant" is not.
* Scale it isn't built for: clusters, high availability, "enterprise-grade", "cloud-scale".
* Numbers we haven't measured, such as check intervals, monitor counts or response times.

## Voice

* Plain, short sentences. Say what happens: "Statusly checks this site every minute", not "Leverage powerful monitoring".
* Calm during outages: state the facts and what to do next. No exclamation marks, no alarm words.
* The same term for the same thing everywhere: monitor, agent, status page, incident, maintenance, notification channel.
