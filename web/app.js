const $ = id => document.getElementById(id);
const shareCode = location.pathname.match(/^\/f\/([A-Za-z0-9_-]{8})$/)?.[1];
let token = localStorage.getItem('token') || '';
let username = '';
let registering = false;

function notify(message, error = false) {
  $('message').textContent = message;
  $('message').hidden = !message;
  $('message').classList.toggle('error', error);
}

async function api(url, options = {}) {
  const headers = new Headers(options.headers);
  if (token) headers.set('Authorization', 'Bearer ' + token);
  const response = await fetch(url, { ...options, headers });
  if (!response.ok) {
    const data = await response.json().catch(() => ({}));
    throw new Error(data.error || `HTTP ${response.status}`);
  }
  return response;
}

function view() {
  $('who').textContent = username ? '@' + username : '';
  $('logout').hidden = !username;
  $('auth').hidden = !!username;
  $('upload').hidden = !username || !!shareCode;
  $('recent').hidden = !!shareCode;
  $('share').hidden = !shareCode;
}

$('changeMode').onclick = () => {
  registering = !registering;
  $('authTitle').textContent = registering ? 'Регистрация' : 'Вход';
  $('authButton').textContent = registering ? 'Зарегистрироваться' : 'Войти';
  $('changeMode').textContent = registering ? 'Уже есть аккаунт? Войти' : 'Создать аккаунт';
  $('inviteField').hidden = !registering;
  $('authForm').elements.invite.required = registering;
  notify('');
};

$('authForm').onsubmit = async event => {
  event.preventDefault();
  const form = event.currentTarget;
  const data = Object.fromEntries(new FormData(form));
  try {
    const response = await api(registering ? '/api/register' : '/api/login', {
      method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(data)
    });
    const result = await response.json();
    token = result.token;
    username = result.username;
    localStorage.setItem('token', token);
    form.reset();
    notify('Вы вошли как @' + username);
    view();
    if (shareCode) await showFile();
  } catch (error) { notify(error.message, true); }
};

$('logout').onclick = () => {
  token = username = '';
  localStorage.removeItem('token');
  notify('');
  view();
  if (shareCode) showFile();
};

$('visibility').onchange = () => {
  const restricted = $('visibility').value === 'restricted';
  $('recipientsField').hidden = !restricted;
  $('uploadForm').elements.recipients.required = restricted;
};

$('uploadForm').onsubmit = async event => {
  event.preventDefault();
  const form = event.currentTarget;
  const file = form.elements.file.files[0];
  if (!file || !file.size || file.size > 10 * 1024 * 1024) {
    notify('Выберите непустой файл до 10 МиБ', true); return;
  }
  try {
    const response = await api('/api/files', { method: 'POST', body: new FormData(form) });
    const data = await response.json();
    const url = location.origin + data.url;
    $('result').replaceChildren();
    const label = document.createElement('p');
    label.textContent = 'Готово! Ссылка:';
    const input = document.createElement('input');
    input.value = url;
    input.readOnly = true;
    input.onclick = () => input.select();
    const link = document.createElement('a');
    link.href = data.url;
    link.textContent = 'Открыть файл';
    $('result').append(label, input, link);
    $('result').hidden = false;
    form.reset();
    $('recipientsField').hidden = true;
    notify('');
    showRecent();
  } catch (error) { notify(error.message, true); }
};

async function showRecent() {
  const list = $('list');
  try {
    const files = await (await api('/api/public')).json();
    list.replaceChildren();
    if (!files.length) { list.textContent = 'Пока нет файлов.'; return; }
    for (const file of files) {
      const row = document.createElement('div');
      const link = document.createElement('a');
      link.href = file.url;
      link.textContent = file.name;
      const meta = document.createElement('small');
      meta.textContent = ` · ${Math.ceil(file.size / 1024)} КиБ · @${file.owner}`;
      row.append(link, meta);
      list.append(row);
    }
  } catch (error) { list.textContent = error.message; }
}

async function showFile() {
  const target = $('file');
  target.replaceChildren();
  try {
    const file = await (await api('/api/files/' + shareCode)).json();
    const name = document.createElement('p');
    name.textContent = file.name + ` (${Math.ceil(file.size / 1024)} КиБ)`;
    const button = document.createElement('button');
    button.textContent = 'Скачать';
    button.onclick = async () => {
      button.disabled = true;
      try {
        const blob = await (await api('/api/files/' + shareCode + '/download')).blob();
        const url = URL.createObjectURL(blob);
        const link = document.createElement('a');
        link.href = url;
        link.download = file.name;
        link.click();
        setTimeout(() => URL.revokeObjectURL(url), 1000);
      } catch (error) { notify(error.message, true); }
      button.disabled = false;
    };
    target.append(name, button);
  } catch (error) { target.textContent = error.message; }
}

(async () => {
  if (token) {
    try { username = (await (await api('/api/me')).json()).username; }
    catch { localStorage.removeItem('token'); token = ''; }
  }
  view();
  if (shareCode) await showFile();
  else await showRecent();
})();
