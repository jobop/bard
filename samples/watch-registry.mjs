// Record acknowledged reports from the isolated loopback lab.
import { createServer, request } from 'node:http'
import { appendFileSync } from 'node:fs'
createServer(async (req, res) => {
  const cn = req.headers['bard-node']
  if (!['alice', 'bob'].includes(cn)) return res.writeHead(403).end()
  const parts = []
  for await (const chunk of req) parts.push(chunk)
  const body = Buffer.concat(parts)
  const upstream = request({
    host: '127.0.0.1', port: 24500,
    method: req.method, path: req.url, headers: req.headers,
  }, reply => {
    if (reply.statusCode === 200 && ['/register', '/register/delta', '/publish'].includes(req.url.split('?')[0])) {
      appendFileSync('reports.jsonl', JSON.stringify({ node: cn, path: req.url.split('?')[0],
        data: JSON.parse(body) }) + '\n')
    }
    res.writeHead(reply.statusCode, reply.headers)
    reply.pipe(res)
  })
  upstream.on('error', () => res.writeHead(502).end())
  upstream.end(body)
}).listen(24505, '127.0.0.1')
