---
name: dry-run-bundle-size
description: Bundled dry-run mails must stay small — one mail with 121 nested .eml was accepted by SMTP but never delivered
metadata:
  type: project
---

The dry-run (Probeversand) collects all mails of a batch and sends them as `.eml`
attachments to the test address (`email.Sender.FlushCollection`). On 2026-12-03 a single
bundle with 121 registration mails (each with CSV + MD attachments) was **accepted by the
SMTP server, so no error was logged, but never arrived**. Mails with few attachments went
through. Since v5.30.2 the bundle is split by `chunkMails` into mails of at most 20 .eml or
5 MiB; that was confirmed to arrive.

**Why:** the loss happens after SMTP accepts the mail, so the backend cannot see it.
"gesendet" in the log does not mean delivered.

**How to apply:** do not raise `maxBundleMails`/`maxBundleBytes` without a test send. If a
bundle goes missing again, lower the limits first.
