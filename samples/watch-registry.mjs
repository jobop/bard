// Test-only mTLS recorder. Forward unchanged requests with the lab identities.
// Keep only acknowledged registration bodies inside the disposable lab.
import { createServer, request } from 'node:https'
import { readFileSync, appendFileSync } from 'node:fs'
const identity = name => ({
  cert: readFileSync(name + '.pem'), key: readFileSync(name + '.key'), ca: readFileSync('ca.pem'),
})
const clients = new Map(['alice', 'bob'].map(n => [n + '.demo', identity(n + '.demo')]))
createServer({ ...identity('registry'), requestCert: true, rejectUnauthorized: true }, async (req, res) => {
  const cn = req.socket.getPeerCertificate().subject.CN
  if (!clients.has(cn)) return res.writeHead(403).end()
  const parts = []
  for await (const chunk of req) parts.push(chunk)
  const body = Buffer.concat(parts)
  const upstream = request({
    host: '127.0.0.1', port: 24500, servername: 'registry.bard', ...clients.get(cn),
    method: req.method, path: req.url, headers: req.headers,
  }, reply => {
    if (reply.statusCode === 200 && ['/register', '/register/delta', '/publish'].includes(req.url.split('?')[0])) {
      appendFileSync('reports.jsonl', JSON.stringify({ node: cn.split('.')[0], path: req.url.split('?')[0],
        data: JSON.parse(body) }) + '\n')
    }
    res.writeHead(reply.statusCode, reply.headers)
    reply.pipe(res)
  })
  upstream.on('error', () => res.writeHead(502).end())
  upstream.end(body)
}).listen(24505, '127.0.0.1')
