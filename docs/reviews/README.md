# Review archive

These are point-in-time snapshots of whole-codebase reviews, each tied to the release it
gated. They record the method used, the full coverage matrix (including the surfaces that
were checked and found sound), and every finding with its resolution or accepted-residual
rationale. They are historical: they reflect the code as it was at that release and are not
kept up to date.

- `security-review-0.9.0.md` — security review that gated 0.9.0.
- `ux-review-0.9.5.md` — whole-product UX and accessibility review that gated 0.9.5.
- `audit-0.11.0.md` — security, performance, and durability audit that gated 0.11.0.
- `review-0.13.0.md` — four-lens review (performance, security, DRY, philosophy) that
  gated the 0.13.0 Blossom-compliance release, over four rounds.

For what actually changed in each release, see [CHANGELOG.md](../../CHANGELOG.md). For the
current security model, guarantees, and known limitations, see
[threat-model.md](../threat-model.md), which supersedes the security-relevant conclusions
of these reviews.
