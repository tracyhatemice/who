import { execFileSync } from "node:child_process";
import crypto from "node:crypto";
import fs from "node:fs";
import path from "node:path";

const CLIENT_SECRET = "who-e2e-client-secret-0123456789";

const e2eDir = path.resolve(import.meta.dirname, "..");
const generatedDir = path.join(e2eDir, ".generated");
const certsDir = path.join(generatedDir, "certs");
const whoDataDir = path.join(generatedDir, "who-data");
const touchDir = path.join(generatedDir, "touch");
const autheliaTemplatePath = path.join(e2eDir, "authelia", "configuration.yml.tmpl");
const autheliaConfigPath = path.join(generatedDir, "authelia-config.yml");

const keepCerts = process.argv.includes("--keep-certs");

function resetWritableDir(dirPath) {
  fs.rmSync(dirPath, { recursive: true, force: true });
  fs.mkdirSync(dirPath, { recursive: true });
  fs.chmodSync(dirPath, 0o777);
}

function generateCerts() {
  const caKey = path.join(certsDir, "ca.key");
  const caCrt = path.join(certsDir, "ca.crt");
  const serverKey = path.join(certsDir, "server.key");
  const serverCrt = path.join(certsDir, "server.crt");

  if (
    keepCerts &&
    fs.existsSync(caKey) &&
    fs.existsSync(caCrt) &&
    fs.existsSync(serverKey) &&
    fs.existsSync(serverCrt)
  ) {
    return;
  }

  fs.rmSync(certsDir, { recursive: true, force: true });
  fs.mkdirSync(certsDir, { recursive: true });

  const serverCsr = path.join(certsDir, "server.csr");
  const serverExt = path.join(certsDir, "server.ext");
  const caSrl = path.join(certsDir, "ca.srl");

  execFileSync("openssl", ["genrsa", "-out", caKey, "2048"], { stdio: "pipe" });
  execFileSync(
    "openssl",
    [
      "req",
      "-x509",
      "-new",
      "-nodes",
      "-key",
      caKey,
      "-sha256",
      "-days",
      "7",
      "-subj",
      "/CN=who-e2e-ca",
      "-addext",
      "basicConstraints=critical,CA:TRUE",
      "-addext",
      "keyUsage=critical,keyCertSign,cRLSign",
      "-out",
      caCrt,
    ],
    { stdio: "pipe" },
  );

  execFileSync("openssl", ["genrsa", "-out", serverKey, "2048"], { stdio: "pipe" });
  execFileSync(
    "openssl",
    ["req", "-new", "-key", serverKey, "-subj", "/CN=app.who.localhost", "-out", serverCsr],
    { stdio: "pipe" },
  );

  fs.writeFileSync(
    serverExt,
    [
      "basicConstraints=CA:FALSE",
      "keyUsage=digitalSignature,keyEncipherment",
      "extendedKeyUsage=serverAuth",
      "subjectAltName=DNS:app.who.localhost,DNS:auth.who.localhost,DNS:who.localhost",
      "",
    ].join("\n"),
  );

  execFileSync(
    "openssl",
    [
      "x509",
      "-req",
      "-in",
      serverCsr,
      "-CA",
      caCrt,
      "-CAkey",
      caKey,
      "-CAcreateserial",
      "-out",
      serverCrt,
      "-days",
      "7",
      "-sha256",
      "-extfile",
      serverExt,
    ],
    { stdio: "pipe" },
  );

  for (const tempFile of [serverCsr, serverExt, caSrl]) {
    fs.rmSync(tempFile, { force: true });
  }

  fs.chmodSync(caKey, 0o600);
  fs.chmodSync(caCrt, 0o644);
  fs.chmodSync(serverKey, 0o644);
  fs.chmodSync(serverCrt, 0o644);
}

function autheliaPBKDF2Hash(secret, iterations = 100000) {
  const salt = crypto.randomBytes(16);
  const dk = crypto.pbkdf2Sync(secret, salt, iterations, 64, "sha512");
  const ab64 = (buf) => buf.toString("base64").replace(/\+/g, ".").replace(/=+$/, "");
  return `$pbkdf2-sha512$${iterations}$${ab64(salt)}$${ab64(dk)}`;
}

function renderAutheliaConfig() {
  const { privateKey } = crypto.generateKeyPairSync("rsa", {
    modulusLength: 2048,
    privateKeyEncoding: { type: "pkcs8", format: "pem" },
    publicKeyEncoding: { type: "spki", format: "pem" },
  });

  const indentedPem = privateKey
    .trimEnd()
    .split("\n")
    .map((line) => `          ${line}`)
    .join("\n");

  const template = fs.readFileSync(autheliaTemplatePath, "utf8");
  const rendered = template
    .replace("{{JWKS_PEM_INDENTED}}", () => indentedPem)
    .replace("{{CLIENT_SECRET_HASH}}", () => autheliaPBKDF2Hash(CLIENT_SECRET));

  fs.writeFileSync(autheliaConfigPath, rendered, "utf8");
  fs.chmodSync(autheliaConfigPath, 0o644);
}

fs.mkdirSync(generatedDir, { recursive: true });
resetWritableDir(whoDataDir);
resetWritableDir(touchDir);
generateCerts();
renderAutheliaConfig();

console.log(`Prepared E2E fixtures in ${generatedDir}`);
