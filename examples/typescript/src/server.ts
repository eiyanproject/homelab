import { createServer } from "node:http";

const page = `<!doctype html>
<html lang="en"><head><meta charset="utf-8"><title>Sample</title></head>
<body>
  <h1>Sample app</h1>
  <button id="add">Add one</button> <output id="count">0</output>
  <script>
    let n = 0;
    document.getElementById("add").addEventListener("click", () => {
      n += 1;
      document.getElementById("count").textContent = String(n);
    });
  </script>
</body></html>`;

const port = Number(process.env.PORT ?? 4173);
createServer((req, res) => {
  if (req.url === "/healthz") {
    res.writeHead(200, { "content-type": "application/json" }).end('{"status":"ok"}');
    return;
  }
  res.writeHead(200, { "content-type": "text/html; charset=utf-8" }).end(page);
}).listen(port, "127.0.0.1", () => console.log(`listening on ${port}`));
