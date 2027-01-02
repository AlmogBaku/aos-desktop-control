# Learn from a recording

1. Call {{tool: desktop/ask_human}} with `teach: true`. The person can then record while they have control, and explain
   aloud. Only for showing you something: never for a login, a CAPTCHA or a payment.
2. On "recording saved: <name>/<session>", call {{tool: desktop/recording_read}} with that recording. Behind a link they only
   write "done": call it with the browser's name to find the recording.
3. Its steps say what they did, and `Narration` why. Open a picture only when a step is unclear.
4. Say the steps back in your own words, and ask about the gaps. What they typed is never in it: ask for the values that
   the task needs.
