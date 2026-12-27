---
name: aos-desktop
description: The view an agent's browser and a guest's desktop have inside a chat.
---

# Design: aos-desktop

One page, shown inside a chat (an MCP App). It answers three questions, in this order: what is happening,
what must I do, and what does the screen look like.

## One frame, two views

`Frame.tsx` draws both the agent's browser (`BrowserScreen`) and the guest's desktop (`DesktopScreen`):

- **Status:** a dot, a title, and one line of detail. Text always says what the colour says.
- **Address** (agent's browser only): the site's name first. A person checks it before they type a password.
- **Picture:** as large as the frame allows. The view is as tall as its content, so the chat has no gap.
- **Action:** one main action. It sits beside the status, and under the picture on a phone.

| Tone | When | Look |
|---|---|---|
| quiet | nothing to do | grey dot |
| waiting | the agent asks for a person | amber dot and header |
| yours | the person drives | violet dot and a violet border around the picture |
| rec | the desktop is recorded | red dot and header, with the time |

What the agent asked for stays visible while the person does it. When the connection is lost, the picture
dims and the view says nothing about who has control. When the chat does not get a message (hand back,
recording saved), the view says so and says what to write.

## Before a recording

Record opens the notice in the place of the picture, not in a dialog. It says what is recorded, that typed
text can be seen in the pictures, what is not recorded, who reads it, and when the pictures are deleted.
Recording starts only from that notice. API.md owns the facts it must state.

## On a phone

A take-over goes to full screen, zoomed to a size a finger can use. One finger moves the picture, two
fingers zoom, a tap clicks. A button opens the phone's keyboard. Targets are 44 px for touch, 36 px for a mouse.

## Keyboard

While a person drives, the picture takes every key. Shift+Escape leaves it and moves to "hand back".

## Colour and type

The host sends its colours as the MCP Apps `--color-*` variables. `styles.css` reads them first and has a
default for each, for light and dark. Violet (action), amber (waiting) and red (recording) are ours. No
colour is written in a component. No font is loaded. The language and the direction come from the host;
`strings.ts` holds English and Hebrew.

## Rules

- `VncScreen` stays behind `memo`: a timer tick must not reconnect the desktop.
- Use logical properties (`ms-`, `ps-`), so the layout works right to left.
- A handle or a stream id is never stored or logged.
