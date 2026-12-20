# Send a phone photo to a yard note through MCP

**Claude needs a Directory connection.** Adding today's per-yard URL by
hand gets text tools only. Give the edge one address for the Directory,
choose the yard at sign-in and keep every existing text call working.
This replaces item 5 of [the connector design](2026-11-04-yardr-ts4d-mcp-connector.md#6-the-beads-it-would-become).

## Evidence checked 20 December 2026

All links below were checked on that date. Client support here means
documented availability. We have no live negotiation trace from these apps.

1. **Protocol.** The [working group](https://github.com/modelcontextprotocol/experimental-ext-file-uploads)
   calls this an “experimental extension”. The [text](https://github.com/modelcontextprotocol/experimental-ext-file-uploads/blob/main/specification/draft/file-uploads.md)
   says “Status: Draft”. Even the download shape awaits group review.
   In `server/discover`, advertise `io.modelcontextprotocol/files` under
   `capabilities.extensions` with `{"upload":{}}`. Omitting `maxInlineBytes`
   disables inline transfer. The client declares `upload`, `download` or
   both under `params._meta["io.modelcontextprotocol/clientCapabilities"].extensions`
   using the same key on `tools/list` and each relevant `tools/call`.
   Settings stay constant through retries. Ignore the extension if its
   revision is unknown.

   The server supplies the transfer targets. It can sign HTTPS URLs itself
   or use its storage provider's signatures. The draft also allows
   same-origin credentials. It sets no fixed lifetime. `expiresAt` is
   optional and an upload cannot outlive its required expiring `requestState`.
   Each `x-mcp-file` object needs a unique call-local ID, decoded byte
   count and MIME type (`application/octet-stream` if unknown). Name and
   SHA-256 digest are optional. `maxSize` and `accept` can constrain the
   tool. There is no universal byte limit or MIME list. The two calls
   and the download below use the draft's out-of-band flow.

2. **Revision.** The [draft](https://github.com/modelcontextprotocol/experimental-ext-file-uploads/blob/main/specification/draft/file-uploads.md#file-uploads-and-downloads-extension)
   requires “2026-07-28 and later”. Only 2026-07-28 qualifies among
   [yardr's revisions](../../internal/mcp/server.go). Both legacy
   `initialize` sessions (2025-06-18 and 2025-11-25) keep text only.
   The [floor](../../internal/mcp/mcp.go) stays 2025-06-18.

3. **Go.** [go.mod](../../go.mod) pins v1.9.1, marked “Latest” on the
   [release list](https://github.com/modelcontextprotocol/go-sdk/releases).
   Could not find a newer release or a built-in files handler. The
   [SDK](https://github.com/modelcontextprotocol/go-sdk/blob/v1.9.1/mcp/protocol.go)
   says “AddExtension adds an extension with the given name and settings.”
   Use `ServerCapabilities.AddExtension` and `ClientCapabilities.Extensions`.
   [channel.go](../../internal/mcp/channel.go)'s legacy `Experimental` map
   puts it in the wrong field. A low-level `CallToolResult` with `Meta`
   and nonempty `RequestState` [requests another round](https://github.com/modelcontextprotocol/go-sdk/blob/v1.9.1/mcp/mrtr.go#L40-L45).
   The router pins [v1.8.0](https://github.com/modelcontextprotocol/go-sdk/blob/v1.8.0/mcp/mrtr.go#L39-L63),
   which labels that response complete unless `inputRequests` is present.
   The draft forbids that field on upload. Upgrade the router to v1.9.1
   and test the wire.

4. **Host.** [Anthropic's guide](https://claude.com/docs/connectors/building/files#requirements-for-file-transfers)
   says “Adding your server by URL doesn’t link the connector to your listing.”
   Both directions need installation from the Directory at an exact listed
   address (one or a fixed set). Per-user patterns fail. Submit the listing
   first. Even with storage at the server, get at least one host approved.
   In [Manage](https://claude.ai/directory/manage) open the listing's
   Settings → File hosts → Add hosts, enter the full host and submit for
   review. Allow five minutes after approval. Changed server URLs require
   review again. Could not find a public allow-list or custom URL exception.

5. **Clients.** [Claude Help](https://support.claude.com/en/articles/18534325-send-files-to-connected-apps-and-save-files-from-them)
   lists “Claude for iOS and Android” alongside web and Desktop chats in
   the new experience. All three support send and save, as do Claude Code
   in a terminal, VS Code and the paid Desktop Code tab. Code on the web
   is “saving only, beta”. Remote Control and incognito chats are excluded.
   Pro, Max and Ultra have access. Free chat is rolling out. Eligible Team
   and Enterprise owners enable each direction independently. A phone photo
   can arrive resized. Verify the bytes sent.

## Decision and remaining picks for mckean

**Decided on 20 December 2026.** The edge may keep a one-time upload
record and stage the bytes until that record expires. Only the yard
retains the file in its blob store.

This design requires the edge relay for MCP file transfers. Without
file relay, an MCP endpoint offers all text tools and omits the
extension, file arguments and download targets.

1. **Seek host approval?** Recommend yes, through a listing for one fixed
   edge URL. [Anthropic's fallback](https://claude.com/docs/connectors/building/files#request-approval-for-your-hosts)
   if the portal disables requests is email. Draft only, after listing,
   replacing the example addresses with the published ones.

   > To directory@anthropic.com
   >
   > Subject — File host approval for yardr
   >
   > Please approve files.example.com for uploads and downloads on the
   > yardr listing at https://edge.example.com/mcp. We control both hosts.
   > The file host serves short-lived signed PUT and GET URLs. Can you
   > confirm that file transfers are enabled for this listing?

2. **Publish with a shared address?** Recommend one yard per connection,
   selected after login. If the listing or host is declined, keep Claude
   text-only. Other clients can still negotiate files at per-yard URLs.

## From the phone to the note and back

At yardr-hosted `f48b577`, `router/README.md` (“MCP at the edge”) and
`mcpoauth.go` bind tokens to `/mcp/<handle>/<yard>`. Add `/mcp` as a
distinct OAuth resource. Bind its grant to the selected yard, user and
enrolled device. Reject cross-resource tokens and never take a yard from
tool arguments. Use that device through the hosted door or connected
yard's link. Local `yardr mcp` stays text-only. The draft's stdio targets
require an absolute URL with credentials omitted. There is no local path
transfer and stdio has no host here.

**Offer.** Keep the same tool names. Only a modern list declaring upload
gets optional `files` arrays with `x-mcp-file` on each item. Require the
digest. Set `cacheScope` to `"private"` and separate lists by capability
and user. Recheck every call. If a client sends files after relay becomes
unavailable, refuse the write and explain why. Never drop attachments
and send just the text. With upload advertised, a nonempty file request
without the client upload capability gets `-32021` before any write. Anthropic
[recommends a separate tool and stable lists](https://claude.com/docs/connectors/building/files#mark-the-file-argument).
Test whether Claude declares upload at list time and caches across clients
before enabling it. If it fails, keep the text schema and report the gap.

**Receive.** Check destination permissions, names and [Settings](../api.md#settings)
before issuing targets and again before writing. Enforce `blob_max_bytes`
(default 8 MiB) and `files_max` (currently 64 per note or letter).
Say “receipt.jpg is 9000000 bytes. This yard allows 8388608 per file.”
or “This yard allows 64 files per note. You sent 65.” Substitute actual
limits. Refuse the whole batch before filing, noting or sending.

1. Claude calls `add_a_note` with the note and photo metadata. Empty files
   need no PUT. Verify their digests and, if all files are empty, proceed
   directly to `PutBlob` on the first call. Otherwise return `input_required`,
   opaque `requestState` and one target per nonempty file in
   `_meta["io.modelcontextprotocol/files"].uploads`, without `inputRequests`.
   The edge signs one-file, one-method HTTPS URLs on its approved file host
   with `credentials: "omit"`. Use a fresh random ID as `requestState`.
   In the router's existing MCP database, bind it to principal, connection,
   yard, tool, arguments and targets. Reserve space for records and bytes
   before issuing targets. Keep URLs and state out of logs and model text.
   Keep secret answers outside MCP.
2. Accept one exact-length PUT per target into private, quota-bounded
   temporary space, using server-generated storage names. If staging to
   local disk, create files with mode 0600 under a server-owned directory.
   Never derive paths from file names or IDs. Verify size and digest.
   Follow [Claude's timing](https://claude.com/docs/connectors/building/files#return-an-upload-target)
   with 20 minutes for one upload, 75 for several and state lasting
   one or two hours respectively.
3. After all PUTs succeed Claude repeats the arguments with state. Check
   bindings, permissions and every staged file. Atomically mark the record
   used before any yard write. All router instances must share that record
   and see the same staged bytes. Return `-32602` for invalid, expired or
   spent state. Missing or unverified bytes give `isError: true` without
   running the tool. Use [PutBlob](../../internal/store/blobs.go)
   or [PutBlobPart](../api.md#putblobpart) in chunks up to 384 KiB when
   the encoded device call would exceed 1 MiB. Parts finish in `PutBlob`.
   Use its detected type and returned hash. A 3 MiB JPEG takes eight
   parts and yields one reference.
4. [Keep the record and staged bytes until state expires](https://github.com/modelcontextprotocol/experimental-ext-file-uploads/blob/main/specification/draft/file-uploads.md#repeated-retries),
   even after success. Then delete both, including abandoned uploads.
   If the final response is lost, report the outcome as unknown and
   check the yard before trying again. Never replay the write automatically.

| Tool | Write after all blobs succeed |
|---|---|
| `add_a_note` | Pass `{hash, name}` pairs to `AddNote` with the words. Leave questions open. |
| `reply_to_mail` | Extend [ReplyMail](../../internal/store/mailreply.go) with trailing optional files. Reuse `Mail`'s `mailFiles` validation and `sendMail`, preserving the sender check and answered number. Plain `Mail` loses the thread. An older yard refusing files gets no automatic text resend. |
| `ask_for_something` | Keep `FileBead`'s title and body. Immediately add the first note “Files for this request” with the pairs. If that fails, return the filed ID and direct the person to `add_a_note`. Never file again automatically. |

**Return.** For notes shown by `what_is_happening` and letters shown by
`read_my_mail`, keep names in text. Only a call declaring download gets
ready files in `_meta["io.modelcontextprotocol/files"].downloads` with
safe name, type, size, digest and signed GET URL valid for one hour.
Use only refs on those visible records. Check access before signing and
serve through [GET /user/blobs/<hash>](../../internal/rpc/usernoteblob.go)
as that same live device on every fetch. Stream as attachments, without
redirects. Claude checks length and digest. Its [limits](https://claude.com/docs/connectors/building/files#limits-on-file-transfers)
are ten uploads (eight in Code) and ten downloads per result. Name any
undelivered files and point to footplate. Preserve the mail cursor.

## Beads in order

Estimates are net production Go at yardr `d521141d7` from
`sh .yardr/test sizes`. Store has 106507/106535 lines, RPC 7172/7180.
MCP has no package row. Unlisted files have a 1000-line ceiling.
Recheck before building. No raise needed.

| # | Depot | Title | d/size | Blocks |
|---|---|---|---|---|
| 1 | yardr-hosted | Add the fixed MCP address and bind yard selection at consent | d3/medium | 4, Directory submission |
| 2 | yardr | Export an optional file schema beside the unchanged text golden (MCP new `files.go` +90/1000) | d2/small | 4 |
| 3 | yardr | Carry files through threaded replies and regenerate RPC and API docs (store `mailreply.go` 212→224, +12/28 free, RPC +0, MCP `mcp.go` signature 618→618) | d2/small | 5 |
| 4 | yardr-hosted | Import both schemas, update SDK and test discovery, list isolation and text fallback with transfers disabled by default | d2/medium | 5, 6 |
| 5 | yardr-hosted | Sign and stage uploads, reject replay and attach files on all three writes | d3/large | 7 |
| 6 | yardr-hosted | Return authorized note and mail downloads over both routes | d2/medium | 7 |
| 7 | yardr-hosted | Verify both routes with stand-ins, then a synthetic phone receipt and PDF round trip on approved Claude accounts | d2/medium | rollout |

Run stand-ins before exposure. Directory installation and host approval
gate the Claude trial. Exercise both legacy revisions, revoked devices,
expired targets, over-limit files and a failed first note. Disable file
relay and verify text still works. Race two retries, then retry again
after a router restart. Expect one note and cleanup at expiry.
