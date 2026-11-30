# Remote control of a session

The routes the dashboard and every official client use to drive another session: send it a message,
tell it to display something, start or steer playback, and attach a second user to it. Every one of
them answers the HTTP call and pushes the actual command over the target session's `/socket`
connection — the observable result is the WebSocket frame, not the response body.

Probed black-box on the 12.2 reference server with a real socket open on the target session.

Scenarios: [`../scenarios/session-control.json`](../scenarios/session-control.json).

## <a id="who"></a>Who may control a session

- **session.control.R1** A caller may address a session when any of these holds: the caller has no
  user (an API key); the target session has no user; the caller's own user is the target session's
  user or one of its additional users. Otherwise the caller needs
  `EnableRemoteControlOfOtherUsers` in their policy, and gets **403** without it (measured: a plain
  account without the flag controlling another account's session answered `403`; the same call
  answered `204` once the flag was granted). Being an administrator is **not** what grants this — an
  administrator whose policy has the flag on passes for that reason alone.
- **session.control.R2** The target is looked up by the session `Id` (`GET /Sessions[].Id`), never by
  `DeviceId`; an id that names no tracked session is **404** with the plain-text body
  `Error processing request.` (the reference's own generic failure text, not a problem document).
  Anonymous is **401**.
- **session.control.R3** Success is **204** with an empty body, **also when the target session has no
  open socket** to receive the command: nothing is delivered and the call still answers `204`
  (measured: the reference's own comment says the same, and a session whose client never connected a
  socket answers `204` with nothing on the wire).

## <a id="message"></a>POST /Sessions/{sessionId}/Message

| Part | Name | Effect |
|---|---|---|
| body | `Header` | Title. Absent or blank becomes `Message from Server`. |
| body | `Text` | Required; absent or empty is **400** (validation problem document). |
| body | `TimeoutMs` | Optional; goes into `Arguments.TimeoutMs` as text. |

- **session.control.R4** The push is a `GeneralCommand` frame whose `Data` is
  `{"Name":"DisplayMessage","ControllingUserId":"00000000000000000000000000000000","Arguments":{"Header":...,"Text":...}}`
  — the `ControllingUserId` is the **all-zero id**, not the caller's, and `TimeoutMs` appears in
  `Arguments` only when the request carried it.

## <a id="general"></a>POST /Sessions/{sessionId}/Command[/{command}], /System/{command}

- **session.control.R5** `POST /Sessions/{sessionId}/Command/{command}` and
  `/Sessions/{sessionId}/System/{command}` (both take the same `GeneralCommandType` value) push
  `{"Name":"<command>","ControllingUserId":"<caller's user id>","Arguments":{}}` — an empty
  `Arguments` object, always present. The two paths are otherwise identical; `System` is a second
  spelling of the same operation. A value that is not a known command is **400** (validation problem
  document).
- **session.control.R6** `POST /Sessions/{sessionId}/Command` takes the whole `GeneralCommand` body:
  `Name` is pushed through, `Arguments` is echoed unchanged (measured with `{"Volume":"7"}`), and
  `ControllingUserId` from the body is **overwritten** with the caller's own user id (the all-zero id
  for an API key). A body that is not JSON, or has no `Name`, is **400**.

## <a id="viewing"></a>POST /Sessions/{sessionId}/Viewing

| Part | Name | Effect |
|---|---|---|
| query | `itemType` | Required (`BaseItemKind`). |
| query | `itemId` | Required; not validated against the catalog. |
| query | `itemName` | Required; what the client shows. |

- **session.control.R7** The push is
  `{"Name":"DisplayContent","ControllingUserId":"00000000000000000000000000000000","Arguments":{"ItemId":...,"ItemName":...,"ItemType":...}}`
  — again the all-zero controlling id. A missing required query member is **400**.

## <a id="play"></a>POST /Sessions/{sessionId}/Playing

| Part | Name | Effect |
|---|---|---|
| query | `playCommand` | `PlayNow`, `PlayNext`, `PlayLast`, `PlayInstantMix`, `PlayShuffle`. Absent behaves as `PlayNow` (the enum's own zero value); any other value is **400**. |
| query | `itemIds` | Comma-separated ids. Ids that name nothing are dropped, so an empty or all-invalid list pushes an empty `ItemIds` array. |
| query | `startPositionTicks` | Optional, pushed back unchanged. |
| query | `mediaSourceId` | Optional, pushed back unchanged. |
| query | `audioStreamIndex` | Optional, pushed back unchanged. |
| query | `subtitleStreamIndex` | Optional, pushed back unchanged. |
| query | `startIndex` | Optional, pushed back unchanged. |

- **session.control.R8** The push is a `Play` frame:
  `{"ItemIds":[...],"PlayCommand":"PlayNow","ControllingUserId":"<caller>"}` with the optional
  members present only when the request carried them (`StartPositionTicks`, `MediaSourceId`,
  `AudioStreamIndex`, `SubtitleStreamIndex`, `StartIndex`). `ItemIds` is **always** present, an empty
  array included.
- **session.control.R9** `PlayShuffle` shuffles the resolved items and pushes `PlayCommand`
  `PlayNow`; `PlayInstantMix` replaces the items with the instant mix of the named item and pushes
  `PlayNow` as well. With no items to resolve both behave like `PlayNow` over an empty list.
- **session.control.R10** [untestable: the fixture tree has no item the policy of the target's user
  forbids] An item the target session's own user may not play makes the whole call **400**
  (`"<user> is not allowed to play media."`), so a command never starts playback the target's own
  policy would refuse.

## <a id="playstate"></a>POST /Sessions/{sessionId}/Playing/{command}

| Part | Name | Effect |
|---|---|---|
| path | `command` | `Stop`, `Pause`, `Unpause`, `NextTrack`, `PreviousTrack`, `Seek`, `Rewind`, `FastForward`, `PlayPause`; anything else is **400**. |
| query | `seekPositionTicks` | Only read for `Seek`. |
| query | `controllingUserId` | Overwritten with the caller's user id; preserved only for an API-key caller. |

- **session.control.R11** The push is a `Playstate` frame:
  `{"Command":"Pause","ControllingUserId":"<caller>"}`, with `SeekPositionTicks` present only for
  `Seek` (measured `{"Command":"Seek","SeekPositionTicks":12345678,...}`).

## <a id="additional"></a>POST/DELETE /Sessions/{sessionId}/User/{userId}

- **session.control.R12** `POST` attaches a second user to the session: **204**, and
  `GET /Sessions` then lists it in `AdditionalUsers` as `{"UserId","UserName"}`. Attaching the
  session's own primary user is **400**; attaching one already attached is a **204** no-op. `DELETE`
  removes it (**204**; removing a user that is not attached is a **204** no-op, removing the primary
  user is **400**).
- **session.control.R13** Only the caller's own user, or an administrator, may *attach* a user
  (**403** for a non-administrator attaching somebody else): playback progress reported by the
  session is written into every attached user's own play state. Removing requires only the control
  permission of R1.

## <a id="logout"></a>POST /Sessions/Logout

- **session.control.R14** The route revokes **the token of the request** and drops that device's
  session from `GET /Sessions` (measured: the session disappears from the list at once, and the token
  then answers `401`). Other tokens of the same user on other devices are untouched. An API key
  answers **204** and stays valid (it belongs to no session).

## Known differences

None measured. The frame shapes above are the reference's own bytes.

## Rule → scenarios

| Rule | Scenarios |
|---|---|
| `session.control.R2` | `session.control.errors` |
| `session.control.R4` | `session.control.message` |
| `session.control.R5`, `R6` | `session.control.general` |
| `session.control.R7` | `session.control.viewing` |
| `session.control.R8`, `R9` | `session.control.play` |
| `session.control.R11` | `session.control.playstate` |
| `session.control.R12`, `R13` | `session.control.additional-users` |
| `session.control.R1` | `session.control.permissions` |
| `session.control.R14` | `session.control.logout` |
