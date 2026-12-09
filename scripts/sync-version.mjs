// Copies the version changesets wrote into package.json to the Claude plugin's manifest,
// so the plugin and the release tag always agree.
import { readFileSync, writeFileSync } from "node:fs";

const { version } = JSON.parse(readFileSync("package.json", "utf8"));
const path = ".claude-plugin/plugin.json";
const text = readFileSync(path, "utf8");
const next = text.replace(/("version":\s*")[^"]*(")/, `$1${version}$2`);
if (next === text && !text.includes(`"version": "${version}"`)) {
  console.error(`sync-version: no "version" field in ${path}`);
  process.exit(1);
}
writeFileSync(path, next);
console.log(`${path}: ${version}`);
