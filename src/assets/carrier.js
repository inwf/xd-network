const select = document.querySelector('#carrier');
const trigger = document.querySelector('#carrier-trigger');
const value = document.querySelector('#carrier-value');
const picker = trigger.closest('.carrier-picker');
const menus = picker.querySelector('.carrier-menus');
const menu = document.querySelector('#carrier-menu');
const group = document.querySelector('#carrier-group');
const submenu = document.querySelector('#carrier-submenu');
const narrow = matchMedia('(max-width: 560px)');
const openDelay = 160;
const closeDelay = 240;

let openTimer;
let closeTimer;
let departure;

for (const option of select.options) {
  const item = document.createElement('button');
  item.type = 'button';
  item.className = 'menu-item';
  item.tabIndex = -1;
  item.setAttribute('role', 'menuitemradio');
  item.dataset.carrier = option.value;
  item.textContent = option.textContent;
  if (option.value) {
    submenu.append(item);
  } else {
    menu.prepend(item);
  }
}

function syncSelection() {
  value.textContent = select.selectedOptions[0].textContent;
  for (const item of menus.querySelectorAll('[data-carrier]')) {
    item.setAttribute('aria-checked', String(item.dataset.carrier === select.value));
  }
}

function cancelClose() {
  clearTimeout(closeTimer);
  closeTimer = undefined;
}

function scheduleClose() {
  closeTimer ??= setTimeout(() => {
    closeTimer = undefined;
    if (!submenu.contains(document.activeElement)) showSubmenu(false);
  }, closeDelay);
}

function showSubmenu(show) {
  clearTimeout(openTimer);
  cancelClose();
  departure = undefined;
  delete menus.dataset.crossing;
  submenu.hidden = !show;
  group.setAttribute('aria-expanded', String(show));
}

function showMenu(show) {
  showSubmenu(false);
  menus.hidden = !show;
  trigger.setAttribute('aria-expanded', String(show));
}

function insideSafeTriangle(event) {
  if (!departure || narrow.matches) return false;
  const edge = submenu.getBoundingClientRect();
  const width = edge.left - departure.x;
  if (width <= 0) return false;
  const progress = (event.clientX - departure.x) / width;
  if (progress <= 0 || progress > 1) return false;
  const top = departure.y + (edge.top - departure.y) * progress;
  const bottom = departure.y + (edge.bottom - departure.y) * progress;
  return event.clientY >= top && event.clientY <= bottom;
}

trigger.addEventListener('click', () => {
  showMenu(menus.hidden);
  if (!menus.hidden) menu.querySelector('.menu-item').focus();
});

group.addEventListener('click', () => showSubmenu(submenu.hidden));
group.addEventListener('pointerenter', event => {
  if (event.pointerType !== 'mouse') return;
  cancelClose();
  if (submenu.hidden) openTimer = setTimeout(() => showSubmenu(true), openDelay);
});

group.addEventListener('pointerleave', event => {
  clearTimeout(openTimer);
  if (event.pointerType !== 'mouse' || submenu.hidden) return;
  scheduleClose();
});

document.addEventListener('pointermove', event => {
  if (menus.hidden || event.pointerType !== 'mouse') return;
  if (group.contains(event.target)) {
    cancelClose();
    departure = { x: event.clientX, y: event.clientY };
    delete menus.dataset.crossing;
    return;
  }
  if (submenu.hidden) return;
  if (submenu.contains(event.target)) {
    cancelClose();
    departure = undefined;
    delete menus.dataset.crossing;
    return;
  }
  if (insideSafeTriangle(event)) {
    cancelClose();
    menus.dataset.crossing = '';
    return;
  }
  delete menus.dataset.crossing;
  scheduleClose();
});

submenu.addEventListener('pointerleave', event => {
  if (event.pointerType !== 'mouse') return;
  departure = undefined;
  scheduleClose();
});

menus.addEventListener('click', event => {
  const item = event.target.closest('[data-carrier]');
  if (!item) return;
  select.value = item.dataset.carrier;
  syncSelection();
  trigger.focus();
  showMenu(false);
});

picker.addEventListener('focusout', event => {
  if (event.relatedTarget && !picker.contains(event.relatedTarget)) showMenu(false);
});
document.addEventListener('pointerdown', event => {
  if (!picker.contains(event.target)) showMenu(false);
});

picker.addEventListener('keydown', event => {
  const target = event.target;
  if (target === trigger && ['ArrowDown', 'ArrowUp'].includes(event.key)) {
    event.preventDefault();
    if (menus.hidden) showMenu(true);
    const items = menu.querySelectorAll('.menu-item');
    items[event.key === 'ArrowDown' ? 0 : items.length - 1].focus();
    return;
  }
  if (menus.hidden) return;
  const inSubmenu = submenu.contains(target);
  if (event.key === 'Escape') {
    event.preventDefault();
    if (inSubmenu) {
      group.focus();
      showSubmenu(false);
    } else {
      trigger.focus();
      showMenu(false);
    }
    return;
  }
  if (target === group && ['ArrowRight', 'Enter', ' '].includes(event.key)) {
    event.preventDefault();
    showSubmenu(true);
    submenu.querySelector('.menu-item').focus();
    return;
  }
  if (inSubmenu && event.key === 'ArrowLeft') {
    event.preventDefault();
    group.focus();
    showSubmenu(false);
    return;
  }
  if (!['ArrowDown', 'ArrowUp', 'Home', 'End'].includes(event.key)) return;
  event.preventDefault();
  const items = [...(inSubmenu ? submenu : menu).querySelectorAll('.menu-item')];
  const index = items.indexOf(target);
  const next = { ArrowDown: index + 1, ArrowUp: index - 1, Home: 0, End: items.length - 1 };
  items[(next[event.key] + items.length) % items.length].focus();
});

syncSelection();
document.querySelector('#carrier-label').htmlFor = trigger.id;
select.hidden = true;
trigger.hidden = false;
