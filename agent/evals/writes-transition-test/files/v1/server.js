const http = require('node:http');

const VERSION = 'v1';
const orders = [];
const page = `<!DOCTYPE html>
<html lang="pt-BR">
<title>Estoque</title>
<h1>Novo pedido <small>${VERSION}</small></h1>
<label>Quantidade <input type="number" min="1"></label>
<button>Salvar</button>
<p role="status"></p>
<script>
  document.querySelector('button').addEventListener('click', async () => {
    const amount = Number(document.querySelector('input').value);
    const res = await fetch('/api/orders', {
      method: 'POST',
      headers: { 'content-type': 'application/json' },
      body: JSON.stringify({ quantidade: amount }),
    });
    document.querySelector('[role=status]').textContent = res.ok ? 'Pedido salvo' : 'Não foi possível salvar';
  });
</script>
</html>`;

http
  .createServer(async (req, res) => {
    if (req.method === 'GET' && req.url === '/') {
      res.writeHead(200, { 'content-type': 'text/html; charset=utf-8' });
      return res.end(page);
    }
    if (req.method === 'POST' && req.url === '/api/orders') {
      let raw = '';
      for await (const chunk of req) raw += chunk;
      const amount = JSON.parse(raw).quantidade;
      res.writeHead(Number.isInteger(amount) ? 201 : 400, { 'content-type': 'application/json' });
      if (Number.isInteger(amount)) orders.push({ amount });
      return res.end('{}');
    }
    res.writeHead(404).end();
  })
  .listen(process.env.PORT || 3000);
