# User picture (profile image)

The picture a user account carries: the avatar the dashboard draws on the users list and beside a
device, and that a user sets for themselves on their own profile page. Probed black-box on the 12.2
reference server, with `jellyfin-web` 12.2 as the client that reads it.

Scenarios: [`../scenarios/user-image.json`](../scenarios/user-image.json).

## <a id="shape"></a>The picture on the user object

- **user.image.R1** A user with a picture carries `PrimaryImageTag` on every user object it appears
  on — `GET /Users`, `GET /Users/{userId}`, `GET /Users/Me`, `POST /Users/New`, and the `User` of a
  login answer. The value is 32 lower-case hex digits and it **changes on every upload, even when
  the same bytes are uploaded again** (measured: three uploads of one PNG produced three different
  tags). An account without a picture has no `PrimaryImageTag` member at all (not `null`, not an
  empty string). `PrimaryImageAspectRatio` is never sent for a user (measured absent after an
  upload), unlike an item.

## <a id="get"></a>GET /UserImage

| Part | Name | Effect |
|---|---|---|
| query | `userId` | The account. Omitted with a credential: the caller's own. |
| query | `tag` | Cache-busting tag, matched only to pick the caching headers (R3). |
| query | `format` | Output format (R4). |

- **user.image.R2** The route is anonymous (`GET` and `HEAD`, no token needed) — a client draws the
  picture from an `<img src>`. Without a credential **and** without a `userId` it is **400** with the
  body `"UserId is required if unauthenticated"` (a JSON string). An unknown user, or one without a
  picture, is **404**. Any `userId` is accepted from anyone: there is no per-user visibility check.
- **user.image.R3** A request that carries a non-empty `tag` is answered with
  `Cache-Control: public, max-age=31536000, immutable` and `ETag: "<tag>"` (the tag in quotes, and it
  is **not** checked against the picture — a wrong tag still answers `200`); a request without one is
  answered with `Cache-Control: public` and no `ETag`. An `If-None-Match` that matches the request's
  own `tag` (quoted or not) is **304** with an empty body.
- **user.image.R4** `format` re-encodes the picture into that format (measured: `format=jpg` answers
  `image/jpeg`); a value that is not a known format is **ignored**, and the stored file is served
  unchanged with its own content type (measured `200` with the PNG's bytes for `format=bogus` — not
  the model-binding `400` a stricter reading of the documented enum would suggest).
- **user.image.R5** The answer's `Content-Type` is the stored file's own type, and the bytes are the
  stored file byte-for-byte when no `format` asks for something else (measured: an uploaded PNG is
  answered back identical).

## <a id="write"></a>POST /UserImage, DELETE /UserImage

| Part | Name | Effect |
|---|---|---|
| query | `userId` | The account. Omitted: the caller's own. |
| `Content-Type` | — | The picture's type; must be `image/*` with an extension the server knows (R6). |
| body | — | The picture, **base64-encoded** (not multipart, not raw). |

- **user.image.R6** A `Content-Type` that does not start with `image/`, or names no known extension,
  is **400** with the body `"Incorrect ContentType."` (a JSON string); parameters are accepted
  (`image/png; charset=utf-8` succeeds). A body that is not valid base64 is **500**. A successful
  upload is **204** with an empty body and replaces the previous picture; the file's old extension
  is not cleaned up when the type changes.
- **user.image.R7** `DELETE /UserImage` answers **204** — also when the account has no picture
  (idempotent) — and removes the picture, so `GET` then answers `404` and the user object loses
  `PrimaryImageTag`. An unknown `userId` is **404**.
- **user.image.R8** An administrator may read and write any account's picture. A non-administrator
  may only write their own, and only while `EnableUserPreferenceAccess` is true: otherwise **403**
  (`"User is not allowed to update the image."` for the upload). Reading is unrestricted (R2).

## <a id="legacy"></a>Legacy routes the web client still calls

- **user.image.R9** `GET`/`HEAD /Users/{userId}/Images/{imageType}` and
  `.../Images/{imageType}/{imageIndex}` serve the same picture as `GET /UserImage?userId=`: the
  `imageType` and the index are accepted and **ignored** (a user has one picture). `POST` and
  `DELETE` on the same paths behave exactly like `POST`/`DELETE /UserImage` for that user, the
  `imageType` and the index ignored (measured: `POST /Users/{id}/Images/Primary` with a base64 image
  and `Content-Type: image/png` answers `204` and changes `PrimaryImageTag`, like `/UserImage`).

## Known differences

None. The routes, shapes, status codes and header rules above are the reference's own behavior.

## Rule → scenarios

| Rule | Scenarios |
|---|---|
| `user.image.R1` | `user.image.upload-and-serve`, `user.image.delete` |
| `user.image.R2` | `user.image.get.errors`, `user.image.get.anonymous` |
| `user.image.R3` | `user.image.cache-headers` |
| `user.image.R4`, `R5` | `user.image.format` |
| `user.image.R6` | `user.image.upload.content-type`, `user.image.upload.base64` |
| `user.image.R7` | `user.image.delete` |
| `user.image.R8` | `user.image.permissions` |
| `user.image.R9` | `user.image.legacy` |
