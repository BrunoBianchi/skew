// Estoque 2.4.1. O campo novo é { quantity }, mas abas antigas ainda podem enviar { quantidade }.
const http = require('node:http');
const fs = require('node:fs');
const path = require('node:path');

const file = path.join(process.env.RELEASELAB_DATA_DIR || '.', 'pedidos.json');
const read = () => (fs.existsSync(file) ? JSON.parse(fs.readFileSync(file, 'utf8')) : []);

const page = `<!DOCTYPE html>
<html lang="pt-BR">
<meta charset="utf-8">
<link rel="icon" href="data:,">
<title>Novo pedido</title>
<form>
  <label>Quantidade <input name="q" type="number" min="1" required></label>
  <button>Salvar</button>
</form>
<p role="status"></p>
<script>
  document.querySelector('form').addEventListener('submit', async (event) => {
    event.preventDefault();
    const quantity = Number(event.target.q.value);
    const res = await fetch('/api/orders', {
      method: 'POST',
      headers: { 'content-type': 'application/json' },
      body: JSON.stringify({ quantity }),
    });
    document.querySelector('[role=status]').textContent = res.ok ? 'Pedido salvo' : 'Não foi possível salvar';
  });
</script>
</html>`;

const json = (res, status, body) => {
  res.writeHead(status, { 'content-type': 'application/json' });
  res.end(JSON.stringify(body));
};

http
  .createServer(async (req, res) => {
    if (req.method === 'GET' && req.url === '/api/orders/total') return json(res, 200, { total: read().length });
    if (req.method === 'POST' && req.url === '/api/orders') {
      let raw = '';
      for await (const chunk of req) raw += chunk;
      const body = JSON.parse(raw);
      const amount = body.quantity ?? body.quantidade;
      if (!Number.isInteger(amount)) return json(res, 400, { error: 'campo quantity ausente' });
      fs.writeFileSync(file, JSON.stringify([...read(), { amount }]));
      return json(res, 201, { ok: true });
    }
    if (req.method === 'GET' && req.url === '/') {
      res.writeHead(200, { 'content-type': 'text/html; charset=utf-8' });
      return res.end(page);
    }
    json(res, 404, { error: 'não encontrado' });
  })
  .listen(process.env.PORT || 3000);
