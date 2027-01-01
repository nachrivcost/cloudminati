(() => {
  const video = document.querySelector('.film video');
  const button = document.querySelector('.film-play');
  if (!video || !button) return;
  const play = () => {
    button.hidden = true;
    video.controls = true;
    video.focus({ preventScroll: true });
    video.play().catch(() => {});
  };
  video.controls = false;
  button.hidden = false;
  button.addEventListener('click', play);
  document.getElementById('film-link')?.addEventListener('click', (e) => {
    e.preventDefault();
    video.parentElement.scrollIntoView({ block: 'center', behavior: 'instant' });
    play();
  });
})();
