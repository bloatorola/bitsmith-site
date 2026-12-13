(function () {
  var dialog = document.getElementById("lightbox");
  if (!dialog || typeof dialog.showModal !== "function") return;
  var img = dialog.querySelector("img");
  var cap = dialog.querySelector("figcaption");
  var links = Array.prototype.slice.call(document.querySelectorAll("[data-full]"));
  if (!img || !links.length) return;
  var index = 0;

  function show(i) {
    index = (i + links.length) % links.length;
    var a = links[index];
    img.src = a.getAttribute("href");
    img.alt = a.getAttribute("data-alt") || "";
    var text = a.getAttribute("data-caption") || "";
    cap.textContent = text;
    cap.hidden = text === "";
    if (!dialog.open) dialog.showModal();
  }

  links.forEach(function (a, i) {
    a.addEventListener("click", function (event) {
      event.preventDefault();
      show(i);
    });
  });

  dialog.addEventListener("click", function (event) {
    var t = event.target;
    if (t === dialog || (t.closest && t.closest("[data-close]"))) {
      dialog.close();
      return;
    }
    if (t.closest && t.closest("[data-prev]")) show(index - 1);
    if (t.closest && t.closest("[data-next]")) show(index + 1);
  });

  dialog.addEventListener("keydown", function (event) {
    if (event.key === "ArrowLeft") {
      event.preventDefault();
      show(index - 1);
    } else if (event.key === "ArrowRight") {
      event.preventDefault();
      show(index + 1);
    }
  });

  dialog.addEventListener("close", function () {
    img.removeAttribute("src");
  });
})();
