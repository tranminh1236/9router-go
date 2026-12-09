import { DatabaseSync } from "node:sqlite";

const [path, mockBase] = process.argv.slice(2);
const url = new URL(mockBase);
if (url.protocol !== "http:" || url.hostname !== "127.0.0.1" || !url.port || url.username || url.password) {
  throw new Error("Ollama fixture requires an HTTP loopback URL");
}
const db = new DatabaseSync(path);
try {
  db.prepare("INSERT INTO providerConnections (id,provider,authType,name,priority,isActive,data,createdAt,updatedAt) VALUES (?,?,?,?,?,?,?,?,?)").run(
    "conn-ollama-fixture", "ollama-local", "none", "Ollama loopback", 1, 1,
    JSON.stringify({ apiKey: "none", providerSpecificData: { baseUrl: url.origin } }), "2026-12-09", "2026-12-09",
  );
} finally {
  db.close();
}
