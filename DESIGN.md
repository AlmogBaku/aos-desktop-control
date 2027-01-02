---
name: aos-desktop-control
description: The view of a live desktop inside a chat.
---

# Design: the console

One page, shown inside a chat (an MCP App). It answers three questions, in this order: what is happening,
what must I do, and what does the screen look like.

`Screen.tsx` decides what to say and which action to offer. `Frame.tsx` draws it:

- **Status:** a dot, a title, and one line of detail. Text always says what the colour says.
- **Action:** one main action, beside the status, and under the picture on a phone.
- **Picture:** Selkies' own page, with its toolbar for sound, files, clipboard, microphone and camera. While a
  person has control, the screen takes the shape of the view.

| Tone | When | Look |
|---|---|---|
| quiet | nothing to do | grey dot |
| waiting | the agent asks for a person, or something failed | amber dot and header |
| yours | the person drives | violet dot and a violet border around the picture |
| rec | the person is recorded | red dot and header, with the time |

- What the agent asked for stays visible while the person does it.
- A closed desktop opens only when the person asks: scrolling to an old message must not start a container.
- One message shows the live picture: the newest one, or the one where the person pressed "Show here". The others
  say that it is shown elsewhere.
- While the person only watches, a double-click on the picture takes over and a single click says so. With control, every
  click is the page's.
- When the connection is lost, the picture dims.
- When the chat does not get a message, the view says so and says what to write.

## Behind a link

A chat without MCP Apps gets a link to the same page. It first says whose browser this is and has one action,
Continue. After that it is the same view, as large as the window. After Hand back it says to go back to the chat
and write "done", because it cannot write there itself. A link that has ended, or is in use in another browser,
says so and how to get a new one.

## Before a recording

Record is there only for a guest, and for a person who wants to teach the agent (`teach`). A normal takeover does not
offer it.

Record opens the notice in the place of the picture, not in a dialog. It says what is recorded, that typed
text can be seen in the pictures, who reads it, when pictures and audio are deleted, and who turns speech
into text. The voice is a choice. Recording starts only from that notice.

## On a phone

Taking over goes to full screen, and so does a guest's recording. The page inside then becomes as narrow
as a browser window can (500 px), so sites show their mobile layout, and it changes back on a wider view.
A phone held on its side gets the desktop layout. Selkies' toolbar opens the phone's keyboard.
The main action keeps its words and takes the room that is left; the tools beside it (back, paste, record) are icons with
a name. Paste shows only for a finger. It reads the clipboard where it may; in a chat it may not, so a field takes the
place of the buttons, for one paste or one line typed there. Targets are 44 px for a
finger, 36 px for a mouse.

## Colour and type

The chat sends its colours as the MCP Apps `--color-*` variables. `styles.css` reads them first and has a
default for each, for light and dark. Violet (action), amber (waiting) and red (recording) are ours. No
colour is written in a component. No font is loaded. The language and the direction come from the chat;
`strings.ts` holds English and Hebrew. Use logical properties (`ms-`, `ps-`), so the layout works right to left.
