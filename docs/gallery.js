const cards = [...document.querySelectorAll('.gallery-card')];
const filters = [...document.querySelectorAll('[data-filter]')];
const search = document.querySelector('input[type=search]');
const viewer = document.getElementById('image-viewer');
let category = 'All';
let current;
let opener;
const sectionSelect = document.getElementById('viewer-section');
function selectImage(src, label, full) {
  const image = document.getElementById('viewer-image');
  image.src = src;
  image.alt = `Silo Bins: ${label}. Seeded demo data.`;
  document.getElementById('viewer-original').href = src;
  document.getElementById('viewer-full').setAttribute('aria-pressed', String(full));
  document.querySelector('.viewer-image').scrollTo(0, 0);
}
const visibleCards = () => cards.filter(card => !card.hidden);
function filter() {
  const query = search.value.trim().toLocaleLowerCase();
  cards.forEach(card => { card.hidden = (category !== 'All' && card.dataset.category !== category) || !`${card.dataset.title} ${card.dataset.category}`.toLocaleLowerCase().includes(query); });
  const count = visibleCards().length;
  document.getElementById('gallery-count').textContent = `${count} of ${cards.length} screenshots`;
  document.getElementById('gallery-empty').hidden = count !== 0;
}
function show(card) {
  current = card;
  selectImage(card.href, card.dataset.title, true);
  document.getElementById('viewer-title').textContent = card.dataset.title;
  document.getElementById('viewer-category').textContent = `${card.dataset.category} · Seeded demo environment`;
  const sections = JSON.parse(card.dataset.sections || '[]');
  sectionSelect.replaceChildren(new Option('Choose a section…', ''), ...sections.map((section,index) => new Option(`${index+1} of ${sections.length}`,String(index))));
  sectionSelect.disabled = sections.length === 0;
  document.getElementById('viewer-section-note').textContent = sections.length > 1 ? 'Includes lower-page content. Select a section for larger text.' : 'Full screen captured from the running demo.';
  document.getElementById('viewer-position').textContent = `${visibleCards().indexOf(card) + 1} / ${visibleCards().length}`;
  document.querySelector('.viewer-image').scrollTo(0, 0);
}
function move(offset) {
  const list = visibleCards();
  show(list[(list.indexOf(current) + offset + list.length) % list.length]);
}
filters.forEach(button => button.addEventListener('click', () => {
  category = button.dataset.filter;
  filters.forEach(item => item.setAttribute('aria-pressed', String(item === button)));
  filter();
}));
search.addEventListener('input', filter);
cards.forEach(card => card.addEventListener('click', event => {
  if (event.ctrlKey || event.metaKey || event.shiftKey || event.altKey) return;
  event.preventDefault();
  opener = card;
  show(card);
  viewer.showModal();
  document.getElementById('viewer-close').focus();
}));
document.getElementById('viewer-close').addEventListener('click', () => viewer.close());
document.getElementById('viewer-prev').addEventListener('click', () => move(-1));
document.getElementById('viewer-next').addEventListener('click', () => move(1));
sectionSelect.addEventListener('change', () => {
  const section = JSON.parse(current.dataset.sections || '[]')[sectionSelect.value];
  if (section) selectImage(new URL(section.src, document.baseURI).href, section.label, false);
});
document.getElementById('viewer-full').addEventListener('click', () => {
  sectionSelect.value = '';
  selectImage(current.href,current.dataset.title,true);
});
viewer.addEventListener('keydown', event => {
  if (event.target.tagName === 'SELECT') return;
  if (event.key === 'ArrowRight' || event.key === 'ArrowLeft') { event.preventDefault(); move(event.key === 'ArrowRight' ? 1 : -1); }
});
viewer.addEventListener('close', () => opener?.focus());
document.querySelector('.gallery-tools').hidden = false;
