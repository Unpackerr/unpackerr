;(function () {
  var m = document.cookie.match(/(?:^|; )un-theme=([^;]*)/)
  var t = m ? decodeURIComponent(m[1]) : ''
  var dark =
    t === 'dark' ||
    (t !== 'light' && window.matchMedia('(prefers-color-scheme: dark)').matches)
  var mode = dark ? 'dark' : 'light'
  document.documentElement.setAttribute('data-bs-theme', mode)
  document.documentElement.setAttribute('data-un-theme', mode)
})()
