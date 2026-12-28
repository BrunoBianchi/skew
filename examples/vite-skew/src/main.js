import { render } from './inicio.js';

const app = document.querySelector('#app');
const routes = {
  '/': async () => ({ render }),
  // O Vite gera um arquivo separado, com hash no nome, baixado só na primeira visita.
  '/relatorios': () => import('./relatorios.js'),
};

async function show(path) {
  const page = await (routes[path] ?? routes['/'])();
  page.render(app);
}

document.querySelector('nav').addEventListener('click', (event) => {
  const link = event.target.closest('a');
  if (!link) return;
  event.preventDefault();
  history.pushState(null, '', link.pathname);
  show(link.pathname);
});
window.addEventListener('popstate', () => show(location.pathname));
show(location.pathname);
