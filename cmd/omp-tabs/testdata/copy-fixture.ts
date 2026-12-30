// Staged by integration.ps1 only. The fixture never touches the OS clipboard.
import { writeFileSync } from "node:fs";
import { join } from "node:path";
import { installFolds as realFolds } from "./folds-under-test.ts";

// Keep extension helpers that do not require folding enabled available to
// sibling extensions when the real folds module is replaced in integration.
export { IRC_TYPES, isAgentMessage, originalIncomingMode } from "./folds-under-test.ts";

export function installFolds(pi, lang, _copy, attach, wrap, options) {
  return realFolds(pi, lang, (text) => {
    if (process.env.OMP_TABS_RECORD_TEST !== "1") throw Error("Not a test session");
    writeFileSync(join(process.env.USERPROFILE, "detail-copy.txt"), text);
  }, attach, wrap, options);
}
