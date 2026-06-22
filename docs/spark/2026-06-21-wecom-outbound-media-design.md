# WeCom Outbound Media Support

Author: wwj

## Goal

Support sending generated images and files back to WeCom users without changing the existing text reply behavior.

## Existing Behavior

- WeCom text replies for inbound turns use `aibot_respond_msg` stream final frames.
- Workspace image references and recent generated images are resolved into `bus.MediaItem`.
- Before this change, WeCom stream turns appended an "attachments ignored" notice and dropped those media items.

## Protocol

WeCom intelligent robot media sending uses temporary media upload over the existing WebSocket connection:

1. `aibot_upload_media_init`
   - Body: `type`, `filename`, `total_size`, `total_chunks`, `md5`
   - Response body returns `upload_id`
2. `aibot_upload_media_chunk`
   - Body: `upload_id`, `chunk_index`, `base64_data`
   - Chunks are 512 KB before base64 encoding.
3. `aibot_upload_media_finish`
   - Body: `upload_id`
   - Response body returns `media_id`
4. `aibot_send_msg`
   - Body for image: `{ "chatid": "...", "msgtype": "image", "image": { "media_id": "..." } }`
   - Body for file: `{ "chatid": "...", "msgtype": "file", "file": { "media_id": "..." } }`

Each command waits for the matching `headers.req_id` ack before continuing.

## Runtime Flow

- Normal WeCom text stays on the current stream final path.
- After stream final completes, generated media items are sent as separate active WeCom messages.
- Generated workspace files are resolved by the persisted `session_key`, not the IM `chatid`. WeCom `chatid` is still used only as the delivery target.
- Text/data files such as `.md`, `.txt`, `.csv`, `.json`, and `.html` are not auto-attached by workspace scanning. WeCom sends them only when the final reply explicitly references a local file with markdown link syntax, for example `[report](worldcup.md)`.
- `SendMessage` also supports direct WeCom outbound media:
  - `MediaItems` are uploaded and sent.
  - `MediaPaths` are read from local disk and converted into `MediaItems`.
- Media classification is conservative:
  - `image/*` -> WeCom `image`
  - everything else -> WeCom `file`

## Limits

- One upload chunk is 512 KB.
- Max 100 chunks, matching the official SDK behavior.
- Empty files are skipped.
- Individual media send failures are logged and do not abort the whole reply.

## Non-Goals

- Outbound voice/video-specific WeCom message types are not added in this version.
- The generic gateway fallback still controls what workspace files become `MediaItems`; this change only makes WeCom capable of sending what reaches the adapter.
