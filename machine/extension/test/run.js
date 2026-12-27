// Executes ../../../vectors/redact.json against redact.js. Exit 1 on any mismatch.
const R = require("../redact.js");
const { vectors } = require("../../../vectors/redact.json");
const same = (a, b) => JSON.stringify(a) === JSON.stringify(b);
let bad = 0;
for (const v of vectors) {
  let got;
  switch (v.fn) {
    case "reduceUrl": got = R.urlString(R.reduceUrl(v.in)); break;
    case "reduceToken": got = R.reduceToken(v.in); break;
    case "skeleton": got = R.skeleton(v.in, 0); break;
    case "capText": got = R.capText(v.in); break;
    case "isSensitiveKey": got = R.isSensitiveKey(v.in); break;
    case "reduceFormData": got = R.reduceFormData(v.in); break;
    case "headerNames": got = R.headerNames(v.in); break;
    default: console.error("unknown fn", v.fn); bad++; continue;
  }
  if (!same(got, v.out)) { bad++; console.error("MISMATCH", v.fn, JSON.stringify(v.in), "got", JSON.stringify(got), "want", JSON.stringify(v.out)); }
}
console.log(`${vectors.length - bad}/${vectors.length} vectors pass`);
process.exit(bad ? 1 : 0);
