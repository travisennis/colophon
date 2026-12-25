// Keep ordinary GET navigation and browser history as the source of truth.
for (const image of document.querySelectorAll(".jacket img")) {
  const fallback = () => image.remove();
  image.addEventListener("error", fallback);
  if (image.complete && !image.naturalWidth) fallback();
}

const views = document.querySelector(".views");
if (views) {
  const select = view => {
    document.querySelector(".shelf")?.classList.toggle("list", view === "list");
    for (const button of views.querySelectorAll("button")) {
      button.setAttribute("aria-pressed", String(button.dataset.view === view));
    }
  };
  try { select(localStorage.getItem("view") || "grid"); } catch {}
  views.hidden = false;
  views.addEventListener("click", event => {
    const view = event.target.closest("button")?.dataset.view;
    if (!view) return;
    select(view);
    try { localStorage.setItem("view", view); } catch {}
  });
}

// Preview the first five matches. Enter always submits the full paged search.
const form = document.querySelector("form");
const input = form.elements.q;
const matches = document.querySelector("#matches");
const sort = document.querySelector("details");
let pending, timer;
function dismiss() {
  clearTimeout(timer);
  pending?.abort();
  matches.hidden = true;
}
input.addEventListener("input", () => {
  dismiss();
  if (!input.value.trim()) return;
  timer = setTimeout(async () => {
    const request = new AbortController();
    pending = request;
    const params = new URLSearchParams(new FormData(form));
    params.set("limit", "5");
    try {
      const response = await fetch("/api/books?" + params, {signal:request.signal});
      if (!response.ok) return;
      const data = await response.json();
      if (request.signal.aborted) return;
      matches.replaceChildren();
      for (const item of data.groups || data.books) {
        const a = document.createElement("a");
        const url = new URL(item.url, location.origin);
        if (url.origin !== location.origin) continue;
        url.searchParams.delete("limit");
        if (form.elements.limit) url.searchParams.set("limit", form.elements.limit.value);
        a.href = url.href;
        a.textContent = item.title || item.name;
        const byline = document.createElement("small");
        byline.textContent = item.authors?.join(", ") || "";
        a.append(byline);
        matches.append(a);
      }
      const status = document.createElement("p");
      status.textContent = data.total ? data.total + (data.total === 1 ? " match" : " matches") : "No matches found";
      matches.append(status);
      matches.hidden = false;
    } catch { /* Keep native form submission available when offline. */ }
  }, 200);
});
form.addEventListener("focusout", event => {
  if (!form.contains(event.relatedTarget) && event.relatedTarget) dismiss();
});
document.addEventListener("click", event => {
  if (!form.contains(event.target)) dismiss();
  if (sort && !sort.contains(event.target)) sort.open = false;
});
document.addEventListener("keydown", event => {
  if (event.key !== "Escape") return;
  if (sort?.open) {
    sort.open = false;
    sort.querySelector("summary").focus();
  }
  if (!matches.hidden) {
    event.preventDefault();
    dismiss();
    input.focus();
  }
});
window.addEventListener("pagehide", dismiss);
