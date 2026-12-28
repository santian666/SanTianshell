import { copyFileSync, existsSync, mkdirSync, readdirSync, readFileSync, writeFileSync } from "node:fs";
import { basename, extname, join, resolve } from "node:path";
import { defineConfig } from "vite";

const source = resolve("src/node-mode");
const versionJsonPath = resolve("..", "version.json");
const appVersion = (() => {
  try {
    const raw = JSON.parse(readFileSync(versionJsonPath, "utf8"));
    return String(raw.version || "").trim().replace(/^v/i, "");
  } catch {
    return "0.1.78";
  }
})();

export default defineConfig({
  define: {
    __APP_VERSION__: JSON.stringify(appVersion),
  },
  build: {
    target: "chrome94",
  },
  plugins: [{
    name: "node-mode-assets",
    configureServer(server) {
      server.middlewares.use((request, response, next) => {
        const pathname = String(request.url || "").split("?")[0];
        if (!pathname.startsWith("/node-mode/")) return next();
        const rel = pathname.slice("/node-mode/".length);
        let filePath = "";
        let contentType = "";
        if (rel === "index.html") {
          filePath = resolve(source, "index.html");
          contentType = "text/html; charset=utf-8";
        } else if (rel === "style.css") {
          filePath = resolve(source, "style.css");
          contentType = "text/css; charset=utf-8";
        } else if (rel === "embed.css") {
          filePath = resolve("src/node-mode-embed.css");
          contentType = "text/css; charset=utf-8";
        } else if (rel.endsWith(".js") && !rel.includes("..")) {
          filePath = resolve(source, basename(rel));
          contentType = "text/javascript; charset=utf-8";
        }
        if (!filePath || !existsSync(filePath)) return next();
        let content = readFileSync(filePath, "utf8");
        if (rel === "index.html") {
          content = content.replace("</head>", '<link rel="stylesheet" href="./embed.css" /></head>');
        }
        response.statusCode = 200;
        response.setHeader("Content-Type", contentType);
        response.setHeader("Cache-Control", "no-store");
        response.end(content);
      });
    },
    closeBundle() {
      const target = resolve("dist/node-mode");
      const revision = Date.now().toString(36);
      mkdirSync(target, { recursive: true });
      const html = readFileSync(resolve(source, "index.html"), "utf8")
        .replace('href="./style.css"', `href="./style.css?v=${revision}"`)
        .replace('src="./main.js"', `src="./main.js?v=${revision}"`)
        .replace("</head>", `<link rel="stylesheet" href="./embed.css?v=${revision}" /></head>`);
      writeFileSync(resolve(target, "index.html"), html, "utf8");
      for (const entry of readdirSync(source, { withFileTypes: true })) {
        if (entry.isFile() && extname(entry.name) === ".js") {
          copyFileSync(join(source, entry.name), join(target, entry.name));
        }
      }
      copyFileSync(resolve(source, "style.css"), resolve(target, "style.css"));
      copyFileSync(resolve("src/node-mode-embed.css"), resolve(target, "embed.css"));
    },
  }],
});
