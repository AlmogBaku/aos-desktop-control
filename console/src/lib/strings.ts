import { useEffect, useState } from "react";
import { useBridge } from "./bridge";

const en = {
  // the agent's browser
  opening: "Opening the browser…",
  reconnecting: "Connection lost. Reconnecting…",
  stillYours: "You still have control.",
  closed: "The browser is closed",
  closedDetail: "It opens again when the agent needs it.",
  watching: "The agent is browsing",
  asking: "The agent needs you",
  yours: "You have control",
  yoursDetail: "The agent waits until you hand back.",
  other: "Someone else has control",
  handed: "Handed back",
  handedDetail: "The agent continues.",
  handedFailed: "The chat did not get the message. Write to the agent to continue.",
  takeOver: "Take over",
  takingOver: "Taking over…",
  takeAnyway: "Take over anyway",
  handBack: "Done, hand back",
  /** What the chat receives on hand back, so that the agent continues by itself. */
  handBackMessage: "I'm done in the browser. It's yours again, please continue.",
  picture: "The agent's browser",
  // a guest's desktop
  desktopOpening: "Opening the desktop…",
  desktopFailed: "The desktop did not open",
  desktopFull: "No desktop is free right now",
  desktopFullDetail: "Try again in a minute.",
  desktopMoved: "This desktop is open in another tab",
  tryAgain: "Try again",
  ready: "Show the step here",
  readyDetail: "Only this desktop is recorded, not your own computer.",
  readyDetailPhone: "Only this desktop is recorded. It is easier on a computer.",
  record: "Record",
  consent: "Before you record",
  consentRecorded: "Recorded: pictures of this desktop, where you click, and the web pages it opens.",
  consentTyped: "What you type can be seen in the pictures. Do not enter real passwords.",
  consentNot: "Not recorded: your own computer, your camera and your voice.",
  consentKept: (days: string | null) =>
    `The interview team reads it. ${days ? `The pictures are deleted after ${days} days` : "The pictures are deleted later"}; the written steps stay.`,
  start: "Start recording",
  notNow: "Not now",
  startFailed: "The recording did not start. Try again.",
  recording: "Recording",
  recordingDetail: "Do the step as you normally would, and explain it in the chat.",
  stop: "Stop",
  saving: "Saving…",
  stopFailed: "The recording did not stop. Press Stop again.",
  saved: "Saved, thank you",
  savedDetail: "Continue in the chat.",
  savedUntold: (session: string) => `The chat did not get the message. Write there: recording saved: ${session}`,
  recordAgain: "Record again",
  // both
  fullscreen: "Full screen",
  exitFullscreen: "Exit full screen",
  zoomIn: "Zoom in",
  zoomOut: "Show all",
  keyboard: "Keyboard",
  typeHere: "Type into the page",
};

export type Strings = typeof en;

const he: Strings = {
  opening: "הדפדפן נפתח…",
  reconnecting: "החיבור נותק. מתחבר מחדש…",
  stillYours: "השליטה עדיין אצלך.",
  closed: "הדפדפן סגור",
  closedDetail: "הוא ייפתח שוב כשהסוכן יצטרך אותו.",
  watching: "הסוכן גולש",
  asking: "הסוכן צריך אותך",
  yours: "השליטה אצלך",
  yoursDetail: "הסוכן מחכה עד להחזרת השליטה.",
  other: "השליטה אצל מישהו אחר",
  handed: "השליטה הוחזרה",
  handedDetail: "הסוכן ממשיך.",
  handedFailed: "ההודעה לא הגיעה לצ'אט. אפשר לכתוב לסוכן שימשיך.",
  takeOver: "לקיחת שליטה",
  takingOver: "רק רגע…",
  takeAnyway: "לקיחת שליטה בכל זאת",
  handBack: "סיימתי, להחזיר",
  handBackMessage: "סיימתי בדפדפן. השליטה שוב אצלך, אפשר להמשיך.",
  picture: "הדפדפן של הסוכן",
  desktopOpening: "שולחן העבודה נפתח…",
  desktopFailed: "שולחן העבודה לא נפתח",
  desktopFull: "אין כרגע שולחן עבודה פנוי",
  desktopFullDetail: "אפשר לנסות שוב בעוד דקה.",
  desktopMoved: "שולחן העבודה פתוח בלשונית אחרת",
  tryAgain: "ניסיון נוסף",
  ready: "כאן מדגימים את השלב",
  readyDetail: "רק שולחן העבודה הזה מוקלט, לא המחשב שלך.",
  readyDetailPhone: "רק שולחן העבודה הזה מוקלט. נוח יותר ממחשב.",
  record: "הקלטה",
  consent: "לפני שמקליטים",
  consentRecorded: "מוקלט: תמונות של שולחן העבודה הזה, איפה לוחצים, ואילו דפים נפתחים בו.",
  consentTyped: "מה שמקלידים נראה בתמונות. לא להזין סיסמאות אמיתיות.",
  consentNot: "לא מוקלט: המחשב שלך, המצלמה והקול.",
  consentKept: (days) =>
    `צוות הריאיון קורא את ההקלטה. ${days ? `התמונות נמחקות אחרי ${days} ימים` : "התמונות נמחקות בהמשך"}, והשלבים הכתובים נשמרים.`,
  start: "להתחיל להקליט",
  notNow: "לא עכשיו",
  startFailed: "ההקלטה לא התחילה. אפשר לנסות שוב.",
  recording: "מקליט",
  recordingDetail: "לבצע את השלב כרגיל, ולהסביר בצ'אט.",
  stop: "עצירה",
  saving: "שומר…",
  stopFailed: "ההקלטה לא נעצרה. ללחוץ שוב על עצירה.",
  saved: "נשמר, תודה",
  savedDetail: "ממשיכים בצ'אט.",
  savedUntold: (session) => `ההודעה לא הגיעה לצ'אט. לכתוב שם: recording saved: ${session}`,
  recordAgain: "הקלטה נוספת",
  fullscreen: "מסך מלא",
  exitFullscreen: "יציאה ממסך מלא",
  zoomIn: "הגדלה",
  zoomOut: "להציג הכול",
  keyboard: "מקלדת",
  typeHere: "הקלדה לתוך הדף",
};

/** The chat's language and display mode, kept current. */
export function useHost() {
  const bridge = useBridge();
  const [ctx, setCtx] = useState(() => bridge.getHostContext());
  useEffect(() => {
    // The first context can arrive before this subscribes, and an update carries only what changed.
    const read = (change: object = {}) => setCtx((c) => ({ ...c, ...bridge.getHostContext(), ...change }));
    read();
    return bridge.onHostContextChanged(read);
  }, [bridge]);
  return {
    t: ctx?.locale?.startsWith("he") ? he : en,
    fullscreen: ctx?.displayMode === "fullscreen",
    canFullscreen: ctx?.availableDisplayModes?.includes("fullscreen") ?? false,
  };
}
