const menu = document.querySelector('.menu');
const nav = document.querySelector('nav');

function toggleMenu(open) {
  menu.setAttribute('aria-expanded', String(open));
  nav.classList.toggle('open', open);
}

menu.addEventListener('click', () => toggleMenu(!nav.classList.contains('open')));
document.addEventListener('click', event => {
  if (!menu.contains(event.target)) toggleMenu(false);
});
document.addEventListener('keydown', event => {
  if (event.key === 'Escape' && nav.classList.contains('open')) {
    toggleMenu(false);
    menu.focus();
  }
});

const sections = new IntersectionObserver(entries => {
  for (const entry of entries) {
    const link = nav.querySelector(`a[href="#${entry.target.id}"]`);
    if (entry.isIntersecting) link.setAttribute('aria-current', 'location');
    else link.removeAttribute('aria-current');
  }
}, { rootMargin: '-20% 0px -55%' });
for (const link of nav.querySelectorAll('a')) {
  sections.observe(document.querySelector(link.hash));
}

const preview = document.querySelector('.preview');
const modes = document.querySelectorAll('.modes button');
for (const mode of modes) {
  mode.addEventListener('click', () => {
    const image = preview.querySelector('img');
    image.src = preview.href = mode.dataset.src;
    image.alt = `Kurumi ${mode.textContent}控制台：子会话待机、快速配置与运行环境检查`;
    for (const button of modes) button.setAttribute('aria-pressed', String(button === mode));
  });
}
