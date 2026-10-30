#!/usr/bin/env node
/*
 * Regenerates internal/shared/auth/jwttokens_test.go.
 *
 * The fixtures must be signed by the same library the Node service uses
 * (jsonwebtoken@9.0.2) so the interop assertions in auth_test.go prove real
 * wire compatibility instead of self-consistency. Hand-editing the token
 * strings corrupts the signature/claim pairing, so this script is the only
 * supported way to change them.
 *
 * Usage:
 *   mkdir -p /tmp/jwtgen && cd /tmp/jwtgen
 *   npm install jsonwebtoken@9.0.2
 *   node /path/to/this/script.js
 *
 * The IAT/EXP values below are pinned deliberately. An earlier revision signed
 * these with a one-hour TTL relative to whenever the script happened to run,
 * which silently rotted the whole auth suite on a fixed date. Do not reintroduce
 * a relative TTL: TestJsonwebtokenVectorsAreStillValid asserts the invariant.
 */

const fs = require("fs");
const path = require("path");
const jwt = require("jsonwebtoken");

// Fixed claims. Valid vectors expire in 2100; the expired vector stays expired.
const IAT = 1700000000; // 2023-11-14T22:13:20Z
const EXP = 4102444800; // 2100-01-01T00:00:00Z
const EXPIRED = 1700000100; // 1700000000 + 100s

const SECRET = "jwt-secret-for-test";

const vectors = [
  {
    name: "limited_objectId",
    payload: { user: { _id: "u1", email: "a@c" }, request: { limited: true, _id: { id: "u1" } }, data: { scopes: ["order"] } },
    exp: EXP,
    wantID: "u1",
    wantScop: ["order"],
    wantLim: true,
    wantErr: "",
  },
  {
    name: "plain_string_id",
    payload: { user: { _id: "u2" }, request: { limited: false, _id: "u2" }, data: { scopes: [] } },
    exp: EXP,
    wantID: "u2",
    wantScop: null,
    wantLim: false,
    wantErr: "",
  },
  {
    name: "data_only_id",
    payload: { user: {}, data: { _id: "u3", scopes: ["supplier:read"] } },
    exp: EXP,
    wantID: "u3",
    wantScop: ["supplier:read"],
    wantLim: false,
    wantErr: "",
  },
  {
    name: "unicode_email",
    payload: { user: { email: "josé@example.com" }, request: { _id: "u4" }, data: { scopes: [] } },
    exp: EXP,
    wantID: "u4",
    wantScop: null,
    wantLim: false,
    wantErr: "",
  },
  {
    name: "expired",
    payload: { user: { _id: "u9" }, request: { _id: "u9" }, data: { scopes: [] } },
    exp: EXPIRED,
    wantID: "",
    wantScop: null,
    wantLim: false,
    wantErr: "Session Expired!",
  },
];

function goStringList(list) {
  if (list === null) return "nil";
  return `[]string{${list.map((s) => JSON.stringify(s)).join(", ")}}`;
}

const rows = vectors.map((v) => {
  // jsonwebtoken v9 rejects the "timestamp" option, so iat goes in the payload;
  // it is then preserved instead of overwritten with the current time.
  const token = jwt.sign({ ...v.payload, iat: IAT, exp: v.exp }, SECRET, { algorithm: "HS256" });

  // Self-check with the library so we never emit a fixture it would reject.
  let verifyErr = "";
  try {
    jwt.verify(token, SECRET, { algorithms: ["HS256"] });
  } catch (e) {
    verifyErr = e.message;
  }

  const claims = JSON.parse(Buffer.from(token.split(".")[1], "base64url").toString());
  if (claims.iat !== IAT) throw new Error(`${v.name}: iat drifted to ${claims.iat}`);
  if (claims.exp !== v.exp) throw new Error(`${v.name}: exp drifted to ${claims.exp}`);
  if (v.wantErr === "" && verifyErr) throw new Error(`${v.name}: should verify but got ${verifyErr}`);
  if (v.wantErr !== "" && !/expired/i.test(verifyErr)) throw new Error(`${v.name}: should fail verification, got "${verifyErr}"`);

  return `\t{"${v.name}", "${token}", "${v.wantID}", ${goStringList(v.wantScop)}, ${v.wantLim}, "${v.wantErr}"},`;
});

const out = `package auth

// Tokens below were signed by jsonwebtoken@9.0.2, the library the Node service
// uses. Verifying them proves the hand-rolled HS256 implementation is
// wire-compatible rather than merely self-consistent.
//
// GENERATED FILE - do not hand-edit the token strings. Run
// internal/shared/auth/jwttokens/regenerate.js to change them, so the signatures
// and claims stay mutually consistent.
//
// Expiry choice: iat is pinned to ${IAT} (2023-11-14) and the valid vectors expire at
// ${EXP} (2100-01-01). An earlier revision minted tokens with a one-hour TTL relative to
// whenever the fixtures happened to be generated, which silently rotted the whole
// auth suite on a fixed date. These vectors now outlive any plausible test run;
// TestJsonwebtokenVectorsAreStillValid fails loudly if that ever stops being true.
//
// The "expired" vector keeps a short window (${EXPIRED}) so it stays expired forever, and
// TestVerifyJsonwebtokenTokens asserts it is rejected.
//
// jsonwebtoken v9 rejects the "timestamp" option, so iat must be supplied inside
// the payload; it is then preserved rather than overwritten.

var jsonwebtokenVectors = []struct {
\tname     string
\ttoken    string
\twantID   string
\twantScop []string
\twantLim  bool
\twantErr  string
}{
${rows.join("\n")}
}

const jsonwebtokenSecret = "${SECRET}"
`;

const target = path.join(__dirname, "..", "jwttokens_test.go");
fs.writeFileSync(target, out);
console.log(`wrote ${rows.length} verified vectors to ${target}`);
