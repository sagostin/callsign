# Shared and personal texting inboxes — design

**Status:** built, 2026-12-24 (§3), and tried end to end on the test stack with a stand-in carrier: inbound and outbound texts and pictures, members kept apart, claim, resolve and reopen, live updates, the portal page and the public API. Group texting is blocked (§4).

**Goal:** a texting number (SMS and MMS, both ways) is either:
- **shared**, worked by a chosen set of members; or
- **personal**, owned by one person and private to them.

Either way, each outside person who texts the number is their own one-to-one thread. Members work the threads from the admin inbox or the phone portal.

Not in scope: group texting (one thread with several outside people; blocked, see §4), and internal chat between staff.

## 1. Where it starts

- **Each texting number has a mode** (`Destination.sms_mode`):
  - `shared`: every sender gets a `ChatThread`, visible to **every** admin of the tenant, with live updates to the whole tenant.
  - `dedicated`: every sender gets a `Conversation` owned by the one extension in `sms_number_assignments`.
- **Replies are text only** in both modes. Inbound media is stored; nothing sends media.
- **Texting is admin-only:** the phone portal has no inbox.
- **Two models and two send paths:** `ChatThread`/`ChatMessage` and `Conversation`/`Message`.
- **Bugs to fix on the way:**
  - Assigning a number to an extension doesn't check that the extension is the tenant's own.
  - `CreateChatThread` binds the request body straight onto the model.

## 2. Target

### 2.1 Numbers and members

| Mode | Shown as | Members | Who sees its threads |
|---|---|---|---|
| `shared` | Shared inbox | any number of extensions (`sms_number_assignments`), or none | its members, and the tenant's admins |
| `dedicated` | Personal number | exactly one extension, its owner | the owner, and the tenant's admins |

- **Admins:** see every number's threads, for oversight. Each member's own inbox lists only the numbers they're on.
- **A shared number with no members** is worked by admins only, as today.
- **A personal number must have its owner** before it takes texts. Today texts to a personal number with no owner fail.
- **Live updates** (new message, status, claim) go only to clients who may see the thread: admins and the number's members. Today they go to the whole tenant.
- **Sending:** a member's composer offers the numbers they may send from. Those are their shared numbers and their personal number, with `is_default` chosen first.

### 2.2 One thread model (step 2)

Shared and personal threads both become `ChatThread` (channel `sms`), keyed by (tenant, local number, remote number):
- `Conversation`/`Message` are migrated into it, one thread per conversation and each message as a `ChatMessage` with its status and provider ids.
- Then the old tables stop being written.

Every later feature is then built once: read state, claims, media, events and the API.

### 2.3 Shared inbox features (step 4)

- **Each outgoing message records the member who sent it** (`sender_id` = extension) and shows their name.
- **Read state per member:** `chat_thread_reads` (thread, extension, last read message). A member's unread count is theirs alone.
- **Claim:**
  - A member can claim a thread (`assigned_to`), or an admin can assign it.
  - Claimed threads stay visible to every member, marked with who has them. Hiding a claimed thread from the others can be a per-number setting later, if wanted.
  - Resolve and reopen use the thread's `status`; a new inbound text reopens it.
- **New conversation:** a member can start a thread from a shared number.

### 2.4 MMS both ways (step 3)

- **Composer:** attach images (and the carrier-allowed types). They're resized to the carrier's size limit with the existing transcode jobs.
- **Signed media links:** carriers fetch outgoing media from a URL. `GET /media/m/<token>` serves one attachment for a limited time, unauthenticated but unguessable (HMAC of the attachment id and expiry).
- **Adapters:** Telnyx (`media_urls`), CallSign HTTP and the Twilio-compatible adapter (`MediaUrl`) pass the links on.
- **Plan limits:** an MMS counts as one message.

### 2.5 Phone portal (step 5)

- **A Messages page** lists the member's numbers and their threads, with live updates, the composer, claim, resolve and media.
- **Routes:** the inbox routes are opened to portal users. Every read and write checks §2.1's visibility.

### 2.6 API and events (step 6)

- **Events:** `message.*` events carry `thread_id` and, for outbound, the sending extension.
- **Public API:** `GET /v1/threads` and messages in a thread. API keys are already tenant-wide, so no member check applies to them.

## 3. Order of work

1. ✔ **Members and visibility:**
   - membership rules per mode, checked on save (a personal number takes one owner, 409 for a second);
   - the extension check;
   - the visibility rules (`services/messaging/audience.go`), used by the conversation and thread lists, detail and send;
   - live updates only to the audience, over the notifications socket (`inbox_new_message`), which now starts with the API. Before, the inbox's updates went to a socket no page connected to. No page listens to them yet: that comes with steps 4 and 5;
   - a member picker on the numbers page;
   - also fixed: the conversation list sorted by a column that doesn't exist, and `CreateChatThread` only starts internal threads now, taking just a subject.
2. ✔ **One thread model** and the migration:
   - inbound texts to shared and personal numbers go through one path (`routeToThread`): one `ChatThread` per number and outside person, found again however the carrier writes the number and kept when a number changes mode. A new text reopens a resolved thread. Personal numbers now store inbound media too;
   - `conversations_to_threads_v1` moves each conversation and its messages over once, keeping UUIDs, status, provider ids and times, joining a thread already open for the same two numbers, and pointing queue items and history at the new messages. The old tables stay, unwritten;
   - `/api/messaging/conversations` lists texting threads (with `shared` and `last_message`); `/conversations/:id` returns `{thread, messages}` with each message's `direction`; `/api/messaging/send` takes `thread_id` (was `conversation_id`), or `from`/`to`, which starts or continues that person's thread;
   - replies record who sent them: `sender_type` `extension` with the extension, or `user` for an admin with none. Thread replies no longer bind the request body onto the message;
   - `message.received` for a personal number carries `thread_id` and `extension_id` (the owner); `conversation_id` is gone;
   - removed the unused `SMSHandler`.
3. ✔ **MMS both ways:**
   - **sending:** `/api/messaging/send` and thread replies take `multipart/form-data` with `media` files (up to 10: pictures, video, audio, contact cards, PDF; SVG and anything else refused). Pictures over the carrier limit (`MAX_MMS_SIZE_KB`, default 600) are resized, shrinking the picture when lowering quality isn't enough; what can't be made small enough is refused with the reason. Files are stored with the message;
   - **links:** the queue sends each stored file as `PUBLIC_URL/api/media/m/<token>`, signed (HMAC from `JWT_SECRET`) and valid for an hour, made fresh on each attempt. Without `PUBLIC_URL` a send with pictures is refused at once, and one already queued fails with the reason rather than going out without them;
   - **adapters:** Telnyx (`media_urls`), the Twilio-compatible adapter (`MediaUrl`) and the HTTP connector (`media[]`, now with type, size and file name) send the links;
   - **receiving:** inbound media is fetched (through the egress guard, up to 10 MB each) and kept, since carriers' links expire; one that can't be fetched keeps its link;
   - **inbox:** `/api/messaging/attachments/:id` serves a file to those who may see its thread. Only pictures, video and sound show inline; everything else is a download, with `nosniff` and a sandbox policy;
   - **Messages page:** attach button, attachments to send shown with a remove button, pictures and video shown in the conversation, other files open as downloads.
   - Not yet: stored files have no retention limit of their own; they go when their message does.
4. ✔ **Shared inbox features:**
   - **who replied:** each message's `sender_name` (the extension as "101 · Ann Lee", the admin user, or the contact or number);
   - **read state per person** (`chat_thread_reads`): opening a conversation marks it read for that person only; the list gives each person their own `unread`. `POST /conversations/:id/unread {message_id}` makes it unread again from a message;
   - **claim and assign** (`PUT /conversations/:id/assign {extension_id}`, null for nobody): members claim an unclaimed conversation or let go of their own (409 for one someone else has); admins assign it to any member of the number. Claimed conversations stay visible to every member, marked with who has it. An admin with an extension can claim as that extension;
   - **resolve and reopen** (`PUT /conversations/:id/status {status: open|resolved}`); a new text from the person reopens it;
   - **list filters:** `status`, `assigned=me|none|<extension id>`, `number`;
   - **new conversation:** `GET /api/messaging/my-numbers` lists the numbers the person may send from, their default first; sending with `from`/`to` starts or continues that person's thread. A member who starts a new conversation on a shared number has it (claimed for them); continuing one, or a personal number, claims nothing;
   - **live updates:** replies, claims and status changes go to the number's audience as `inbox_new_message`, `inbox_assigned`, `inbox_status`. The Messages page opens the notifications socket (signing in by its first message, not the URL) and refreshes on them;
   - **Messages page:** Open / Mine / Unclaimed / Resolved tabs, a number filter, unread counts, who has each conversation, Claim / Let go (members) or an Assign picker (admins), Resolve / Reopen, sender names on replies, and a New conversation dialog.
5. ✔ **Phone portal inbox:**
   - the portal's Messages page is the same inbox page as the admin one. The eight endpoints it uses are open to portal users (`portalRoutes`), each checked in `portal_access_test.go`: a colleague who isn't a member, or a user in another tenant, sees nothing of the number's;
   - `GET /api/messaging/my-numbers` also returns `extension_id` and `admin`, so the page knows whether to offer Claim or the Assign picker however the person signed in;
   - the portal shows Messages only to people with a texting number;
   - the admin Chat page's endpoints (`/api/chat/*`) stay admin-only.
6. ✔ **API and events:**
   - **public API** (`/api/v1`, scopes `messages:read` and `messages:send`): `GET /threads` (filters `status`, `number`, `remote`, `since`; cursor paging), `GET /threads/{id}`, `PATCH /threads/{id}` (`status`, `assigned_to` as an extension number that works the number, `""` for nobody), `GET /threads/{id}/messages`, `GET /threads/{id}/attachments/{attachmentId}`, `POST /messages` (`thread_id`, or `from`/`to`; text only). Threads are `thr_<uuid>`, messages `msg_<uuid>` as in events, attachments `att_<id>`. Keys with extension or fax box limits are refused (403 `out_of_scope`), since threads aren't filtered by those. A text sent by a key shows the key's name as its sender, and members see it and any change at once;
   - **events:** `message.*` context carries `thread` (`thr_…`) and `thread_id`, and `sender_type`: `contact` for inbound, and for outbound `extension` (with `extension_id` and `extension`), `user` or `api_key` (with `sender_id`), or `missed_call` for the missed-call text. Outbound events now count attachments in `media_count`. Inbound on a personal number keeps `extension_id`, the number's owner;
   - **still to do:** sending pictures through the API (it needs a way to upload them), and `thread.*` events for claims and status changes.

## 4. Blocked: group SMS/MMS

**Status:** blocked, 2026-12-24. Shared inboxes and personal numbers handle conversations with **one** outside person. Group texting (one conversation with several outside people, where everyone sees every reply) isn't supported, and it shouldn't be expected to work.

What happens today:

- **Receiving a group text** (a text sent to our number and other people): it's kept in the one-to-one conversation with the sender, with a note from CallSign in the conversation naming the other recipients and saying that replies go only to the sender. Our number is picked out of the recipient list wherever it appears (Telnyx's `to` and `cc`, or the CallSign HTTP format's `to` list). The note isn't counted as unread and isn't the list preview; the API shows it with `direction: "note"`.
- **Sending to several people:** not possible. Every send has one recipient.

What unblocks it:

1. A thread with several outside numbers (`ChatThread.Participants` exists, unused), matched by the set of numbers, not one remote number.
2. Connectors that can send a group text (`SupportsGroupMMS`): Telnyx sends to a list; carriers differ in whether a group needs MMS and how replies are threaded, so each connector says what it can do.
3. Sending to the group from the inbox and the API, opt-outs per person (one STOP shouldn't silence the others), and events that list every recipient.

