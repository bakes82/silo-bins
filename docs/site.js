const tabs = [...document.querySelectorAll('[data-tour]')];
function selectTab(tab) {
  tabs.forEach(item => {
    const selected = item === tab;
    item.setAttribute('aria-selected', String(selected));
    item.tabIndex = selected ? 0 : -1;
    document.getElementById(item.getAttribute('aria-controls')).hidden = !selected;
  });
}
tabs.forEach((tab, index) => {
  tab.addEventListener('click', () => selectTab(tab));
  tab.addEventListener('keydown', event => {
    let next;
    if (event.key === 'ArrowRight') next = (index + 1) % tabs.length;
    if (event.key === 'ArrowLeft') next = (index - 1 + tabs.length) % tabs.length;
    if (event.key === 'Home') next = 0;
    if (event.key === 'End') next = tabs.length - 1;
    if (next !== undefined) { event.preventDefault(); selectTab(tabs[next]); tabs[next].focus(); }
  });
});
const vocabulary = {
  farm: { bay: 'Bays', manager: 'Bin Steward', hours: 'Gate Hours', pass: 'Gate Pass', crates: 'Crates', arrivals: 'Fresh Harvest', insights: 'Almanac', broadcast: 'Town Crier' },
  generic: { bay: 'Sub-Bins', manager: 'Bin Manager', hours: 'Schedules & Limits', pass: 'Temporary Pass', crates: 'Shared Collections', arrivals: 'New This Week', insights: 'Insights', broadcast: 'Broadcast' },
};
document.querySelectorAll('[data-terms]').forEach(button => button.addEventListener('click', () => {
  const preset = button.dataset.terms;
  document.querySelectorAll('[data-terms]').forEach(item => item.setAttribute('aria-pressed', String(item === button)));
  document.querySelectorAll('[data-term]').forEach(item => { item.textContent = vocabulary[preset][item.dataset.term]; });
  document.getElementById('preset-label').textContent = preset === 'farm' ? 'SILO FARM' : 'GENERIC';
}));
const film = document.querySelector('video');
document.querySelectorAll('[data-seek]').forEach(button => button.addEventListener('click', async () => {
  if (film.readyState < 1) {
    film.preload = 'metadata';
    const loaded = new Promise(resolve => film.addEventListener('loadedmetadata', resolve, { once: true }));
    film.load();
    await loaded;
  }
  film.currentTime = Number(button.dataset.seek);
  await film.play().catch(() => {});
}));
