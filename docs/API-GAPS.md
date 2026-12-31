# API gaps

What the adapter needs from Anam's service API and does not have. Each gap is a change to Anam
first, filed as a card on Anam's board, then adopted here. The adapter does not work around a gap
by doing the core's job. This is the adapter's design backlog against an API that is still growing,
not a list of defects in a running service; everything here is a read the adapter cannot yet make,
never a way in that it should not have.

Checked against the live daemon (v0.220) on 2026-10-10, and against master a452f18 on 2026-10-11
when the first tools were built. Ordered by how much each blocks the goal: answers a person can
check.

| Gap | Today | Blocks | Anam card |
|---|---|---|---|
| ~~A receipted read over the API~~ | Done (card 87): `POST /v1/receipts` publishes the read a projection serves. Adopted by `read_record` | | 87 |
| ~~A read pinned to a ledger position~~ | Done (card 87): `w` reads at a receipt's watermark. Adopted as `read_record`'s `watermark` | | 87 |
| ~~A bound on a read's size~~ | Done (card 88): 413 `result_too_large` with what to narrow by. Passed through as the tool's error | | 88 |
| ~~Paging a large published read~~ | Done (card 92): `POST /v1/receipts` files a read over `max_read_bytes` whole and answers its first page with `page`; `GET /v1/receipts/{hash}?cursor=` reads the rest, and a foreign cursor is 400 `cursor_invalid`. Adopted as `read_record`'s `page` and `page_notice` and the `read_receipt` tool (card 190) | | 92 |
| ~~Payload fields, not whole facets~~ | Done (card 138): `fields`, JSON pointers into the type's schema, answers a `frame` of columns and rows; receipts pin the fields. Adopted as `read_record`'s `fields` | | 138 |
| A query without a projection | Partly answered (anam card 211): a query still names what it reads through, but it can now carry the projection itself, an object of `types`, `statuses`, `max_classification` and optionally `from`, `to`, `shape`, in place of a registered name. `query_record` takes it as `projection_inline`, so no operator step is needed. A query with no projection at all (a default over the whole record, anam card 180) is still not offered | `query_record` asking the model to pick a projection before it can ask a question that spans types; it can now write one in the call, so this remains only for a whole-record default | 180, 211 |
| A receipt without a projection | A read of the canonical, or of one type without a projection, cannot be published: the daemon publishes only what a projection served, and names none the model could pick (card 90) | Citing a read that names no projection; today `read_record` answers it unreceipted and says so | 90 |
| Evidence kind per facet | An entry carries `source`, `source_ref`, `status` and `classification`, but nothing says whether it is a device observation, a person's own assertion or an extraction | Telling a user assertion from an extraction in a result (design §5); the adapter must not infer it from the source name | 93 |
| ~~A reader-only token~~ | Done (anam card 89): every token carries a role. A `reader` token opens every read and `POST /v1/receipts` and nothing that writes the ledger or runs the daemon (403). An `importer` token reads as a reader does, so the `conversation` token behind `save_note` could carry the reads too. Adopted by running the adapter on a reader token in `ANAM_TOKEN_FILE`, not the operator's | | 89 |
| Discovery: coverage | ~~No route lists projections~~ Done (anam card 125): `GET /v1/projections` lists bundled and registered templates, adopted in `describe_record` (card 145). ~~Still no counts or date ranges per type~~ Done (anam card 90): `GET /v1/coverage`, adopted in `describe_record` at its watermark | `describe_record` saying how far back each type goes | 90 |
| One facet by reference | Partly answered upstream: `GET /v1/receipts/{hash}/facets/{facet_id}` (2026-10-21) returns one facet a published read served. Not yet adopted here, so the tools still say no single facet can be read by reference. A facet by id outside any receipt is still not offered | `get_evidence`; a way past one facet over the read bound | 91 |
| Public addresses for the person's pages | A saved selection answers its code and the timeline path; the highlight and select pages are inspector routes, not in API.md, and the daemon knows only its own address. The adapter builds all three on `ANAM_MCP_PUBLIC_URL` (2026-12-31), and over HTTP without it answers the code alone | Links a remote person can open without the adapter knowing the inspector's routes or the deployment's host names | not filed |
| The assertion lifecycle (API §6, stage 2 in API §10) | ~~No write route for a reader~~ `save_fact` (anam card 177) logs a fact of any type under the `conversation` token, validated by the gate and corrected by resending the same identity. Still no dry-run validation and no submission lookup | `validate_assertion`, `get_submission` | 93, 177 |

Not gaps: snapshots (`at`, latest per series, closed series gone), bitemporal reads (`as_of`
with `at`), projections by name, `explain=true` verdicts, Definitions with field descriptions,
and per-entry provenance (`source`, `source_ref`, `content_hash`, `status`, `classification`, and
the artifact version in `versions`).
