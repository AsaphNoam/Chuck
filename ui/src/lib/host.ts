// The serving computer's OS, which the server writes on each HTML entry
// (TS-06.R43). A phone or a remote browser can run a different OS, so nothing
// here may consult the browser's own platform.
const hostOS = () => document.documentElement.dataset.hostOs;

/** Only a Mac server can show the folder panel behind Browse (FS-04.R42). */
export const hostHasFolderPicker = () => hostOS() === "darwin";

/** What people call the computer Chuck runs on: "Mac", or "computer" elsewhere. */
export const hostNoun = () => (hostOS() === "darwin" ? "Mac" : "computer");

/** hostNoun at the start of a sentence. */
export const hostNounCapitalized = () => (hostOS() === "darwin" ? "Mac" : "Computer");
