const $ = (id) => document.getElementById(id);
let mode = "login";
let account = null;
let conversations = [];
let activeConversation = null;
let lastMessageID = 0;
let messagePoll = null;
let conversationPoll = null;
let toastTimer = null;
let liveSocket = null;
let liveRetry = null;
let liveTopic = null;

async function api(path, options = {}) {
  const response = await fetch(path, { credentials: "same-origin", ...options, headers: { ...(options.body ? { "Content-Type": "application/json" } : {}), ...(options.headers || {}) } });
  const raw = await response.text();
  let data = {};
  try { data = raw ? JSON.parse(raw) : {}; } catch { data = { error: raw || "Unexpected server response" }; }
  if (!response.ok) throw new Error(data.error || "Request failed (" + response.status + ")");
  return data;
}
function setVisible(id, visible) { $(id).classList.toggle("hidden", !visible); }
function notify(message) {
  const el = $("toast"); el.textContent = message; setVisible("toast", true);
  clearTimeout(toastTimer); toastTimer = setTimeout(() => setVisible("toast", false), 2800);
}
function showAuthError(message) { $("auth-error").textContent = message || ""; }
function setMode(next) {
  mode = next;
  const registering = mode === "register";
  $("auth-title").textContent = registering ? "Create your account" : "Welcome back";
  $("auth-subtitle").textContent = registering ? "Choose a username and password to get started." : "Sign in to continue your conversations.";
  $("auth-submit").textContent = registering ? "Create account" : "Sign in";
  $("switch-copy").textContent = registering ? "Already have an account?" : "New to WSChat?";
  $("switch-mode").textContent = registering ? "Sign in" : "Create an account";
  $("password").setAttribute("autocomplete", registering ? "new-password" : "current-password");
  showAuthError("");
}
function stopPolling() { clearInterval(messagePoll); clearInterval(conversationPoll); messagePoll = null; conversationPoll = null; }
function showApp(user) {
  account = user;
  setVisible("auth-view", false); setVisible("app-view", true); setVisible("logout", true);
  $("account-label").textContent = "Signed in as @" + user.username;
  $("username").value = ""; $("password").value = "";
  connectLive();
  void loadConversations();
  stopPolling();
  conversationPoll = setInterval(() => void loadConversations(true), 12000);
}
async function checkSession() {
  try { const user = await api("/api/me"); showApp(user); }
  catch { setVisible("auth-view", true); setVisible("app-view", false); setVisible("logout", false); }
}
$("switch-mode").addEventListener("click", () => setMode(mode === "login" ? "register" : "login"));
$("auth-form").addEventListener("submit", async (event) => {
  event.preventDefault(); showAuthError("");
  const username = $("username").value.trim();
  const password = $("password").value;
  if (!/^[A-Za-z0-9_]{2,32}$/.test(username)) { showAuthError("Use 2–32 letters, numbers, or underscores for your username."); return; }
  if (password.length < 10 || password.length > 128) { showAuthError("Your password must be 10–128 characters."); return; }
  const button = $("auth-submit");
  const form = $("auth-form");
  const submitLabel = mode === "register" ? "Create account" : "Sign in";
  button.disabled = true;
  button.textContent = mode === "register" ? "Creating account…" : "Signing in…";
  form.setAttribute("aria-busy", "true");
  try {
    const user = await api(mode === "register" ? "/api/register" : "/api/login", { method: "POST", body: JSON.stringify({ username, password }) });
    showApp(user);
  } catch (error) {
    showAuthError(error.message);
  } finally {
    button.disabled = false;
    button.textContent = submitLabel;
    form.removeAttribute("aria-busy");
  }
});
$("logout").addEventListener("click", async () => {
  stopPolling();
  clearTimeout(liveRetry); liveRetry = null;
  if (liveSocket) { liveSocket.onclose = null; liveSocket.close(); liveSocket = null; }
  liveTopic = null;
  try { await api("/api/logout", { method: "POST" }); } catch { /* local sign-out still clears the view */ }
  account = null; conversations = []; activeConversation = null; lastMessageID = 0;
  setVisible("app-view", false); setVisible("auth-view", true); setVisible("logout", false);
  $("conversation-list").replaceChildren(); $("messages").replaceChildren(); setMode("login");
});
function connectLive() {
  if (!account) return;
  if (liveSocket && (liveSocket.readyState === WebSocket.OPEN || liveSocket.readyState === WebSocket.CONNECTING)) return;
  const scheme = location.protocol === "https:" ? "wss:" : "ws:";
  const socket = new WebSocket(scheme + "//" + location.host + "/ws");
  liveSocket = socket;
  socket.addEventListener("open", () => {
    $("sync-state").textContent = "Live";
    if (activeConversation) subscribeLive(activeConversation.id);
  });
  socket.addEventListener("message", event => {
    let message;
    try { message = JSON.parse(event.data); } catch { return; }
    if (message.type === "message" && activeConversation && message.topic === "dm:" + activeConversation.id) {
      void loadMessages(true); void loadConversations(true);
    }
  });
  socket.addEventListener("close", () => {
    if (liveSocket !== socket || !account) return;
    $("sync-state").textContent = "Reconnecting…";
    liveRetry = setTimeout(() => { liveSocket = null; connectLive(); }, 1800);
  });
  socket.addEventListener("error", () => { $("sync-state").textContent = "Reconnecting…"; });
}
function subscribeLive(id) {
  if (!liveSocket || liveSocket.readyState !== WebSocket.OPEN) return;
  const next = "dm:" + id;
  if (liveTopic && liveTopic !== next) liveSocket.send(JSON.stringify({ type: "unsubscribe", topic: liveTopic }));
  liveTopic = next;
  liveSocket.send(JSON.stringify({ type: "subscribe", topic: next }));
}
function renderConversations() {
  const list = $("conversation-list"); list.replaceChildren();
  $("conversation-count").textContent = conversations.length + (conversations.length === 1 ? " chat" : " chats");
  if (!conversations.length) { const empty = document.createElement("p"); empty.className = "empty"; empty.textContent = "No conversations yet. Search for a username above to start one."; list.append(empty); return; }
  for (const conversation of conversations) {
    const button = document.createElement("button"); button.type = "button"; button.className = "conversation" + (activeConversation?.id === conversation.id ? " active" : "");
    const avatar = document.createElement("span"); avatar.className = "avatar"; avatar.textContent = (conversation.username || "?").slice(0, 1).toUpperCase();
    const copy = document.createElement("span"); copy.className = "conv-copy";
    const name = document.createElement("span"); name.className = "conv-name"; name.textContent = "@" + conversation.username;
    const last = document.createElement("span"); last.className = "conv-last"; last.textContent = conversation.last_message || "Start a conversation";
    copy.append(name, last); button.append(avatar, copy); button.addEventListener("click", () => void selectConversation(conversation)); list.append(button);
  }
}
async function loadConversations(silent = false) {
  try {
    conversations = await api("/api/conversations"); renderConversations();
    if (activeConversation) {
      const current = conversations.find(c => c.id === activeConversation.id);
      if (current) activeConversation = current;
      else { activeConversation = null; lastMessageID = 0; stopPolling(); renderEmptyChat(); }
    }
  } catch (error) { if (!silent) notify(error.message); if (error.message === "authentication required") await checkSession(); }
}
function renderEmptyChat() {
  $("chat-title").textContent = "Choose a conversation"; $("chat-subtitle").textContent = "Select a person or start a new chat.";
  $("messages").replaceChildren(); const empty = document.createElement("div"); empty.className = "empty"; empty.textContent = "Your private conversations live here. Search for a username to start chatting."; $("messages").append(empty); setVisible("composer", false);
}
async function selectConversation(conversation) {
  activeConversation = conversation; lastMessageID = 0; renderConversations();
  subscribeLive(conversation.id);
  $("chat-title").textContent = "@" + conversation.username; $("chat-subtitle").textContent = "Private conversation";
  $("messages").replaceChildren(); const loading = document.createElement("div"); loading.className = "empty"; loading.textContent = "Loading messages…"; $("messages").append(loading);
  setVisible("composer", true); stopPolling();
  await loadMessages();
  messagePoll = setInterval(() => void loadMessages(true), 3500);
  $("message-input").focus();
}
function renderMessages(items, preserveScroll = false) {
  const box = $("messages"); const nearBottom = box.scrollHeight - box.scrollTop - box.clientHeight < 100;
  box.replaceChildren();
  if (!items.length) { const empty = document.createElement("div"); empty.className = "empty"; empty.textContent = "No messages yet. Say hello to @" + activeConversation.username + "."; box.append(empty); return; }
  for (const message of items) {
    const mine = message.sender_id === account.id;
    const wrap = document.createElement("div"); wrap.className = "bubble" + (mine ? " mine" : "");
    const meta = document.createElement("div"); meta.className = "who";
    const when = new Date(message.created_at); const time = Number.isNaN(when.getTime()) ? "" : when.toLocaleString([], { dateStyle: "medium", timeStyle: "short" });
    meta.textContent = (mine ? "You" : "@" + message.sender) + (time ? " · " + time : "") + (message.edited_at ? " · edited" : "");
    const body = document.createElement("div"); body.className = "body"; body.textContent = message.body;
    wrap.append(meta, body);
    if (mine && message.body !== "This message was deleted") {
      const actions = document.createElement("div"); actions.className = "who";
      const edit = document.createElement("button"); edit.type = "button"; edit.className = "link"; edit.textContent = "Edit";
      edit.addEventListener("click", async () => {
        const next = window.prompt("Edit your message:", message.body);
        if (next === null || !next.trim() || next.trim() === message.body) return;
        try {
          await api("/api/messages/" + encodeURIComponent(message.id), { method: "PATCH", body: JSON.stringify({ body: next.trim() }) });
          await loadMessages(); notify("Message updated.");
        } catch (error) { notify(error.message); }
      });
      const remove = document.createElement("button"); remove.type = "button"; remove.className = "link"; remove.textContent = "Delete";
      remove.addEventListener("click", async () => {
        if (!window.confirm("Delete this message?")) return;
        try {
          await api("/api/messages/" + encodeURIComponent(message.id), { method: "DELETE" });
          await loadMessages(); notify("Message deleted.");
        } catch (error) { notify(error.message); }
      });
      actions.append(edit, document.createTextNode(" · "), remove); wrap.append(actions);
    }
    if (mine && message.id) {
      const receipt = document.createElement("div");
      receipt.className = "who";
      receipt.textContent = "Sent";
      wrap.append(receipt);
      // Receipts are fetched only for the most recent 20 outgoing messages.
      if (items.slice(-20).some(item => item.id === message.id)) {
        api("/api/messages/" + encodeURIComponent(message.id) + "/receipts")
          .then(readers => {
            if (!Array.isArray(readers) || !readers.length || !receipt.isConnected) return;
            receipt.textContent = "Seen by " + readers.filter(item => item.read_at).map(item => "@" + item.username).join(", ");
          })
          .catch(() => {});
      }
    }
    box.append(wrap);
  }
  if (!preserveScroll || nearBottom) box.scrollTop = box.scrollHeight;
}
async function loadAttachments(conversationID) {
  const box = $("messages");
  try {
    box.querySelectorAll(".attachment-link").forEach(link => link.remove());
    const files = await api("/api/conversations/" + encodeURIComponent(conversationID) + "/attachments");
    if (!activeConversation || activeConversation.id !== conversationID) return;
    for (const file of files) {
      const link = document.createElement("a");
      link.className = "attachment-link";
      link.href = "/api/attachments/" + encodeURIComponent(file.id);
      link.textContent = "📎 " + file.filename + " · " + formatAttachmentSize(file.size);
      link.target = "_blank";
      link.rel = "noopener";
      box.append(link);
    }
    if (files.length) box.scrollTop = box.scrollHeight;
  } catch (error) { /* attachment listing is an optional part of the conversation */ }
}
function formatAttachmentSize(bytes) {
  if (bytes < 1024) return bytes + " B";
  if (bytes < 1024 * 1024) return (bytes / 1024).toFixed(1) + " KB";
  return (bytes / (1024 * 1024)).toFixed(1) + " MB";
}

async function loadMessages(silent = false) {
  if (!activeConversation) return;
  const id = activeConversation.id;
  try {
    const items = await api("/api/conversations/" + encodeURIComponent(id) + "/messages");
    if (!activeConversation || activeConversation.id !== id) return;
    const newest = items.length ? items[items.length - 1].id : 0;
    if (newest !== lastMessageID || !silent) { renderMessages(items, silent); lastMessageID = newest; $("sync-state").textContent = "Synced"; if (items.some(item => item.sender_id !== account.id)) { void api("/api/conversations/" + encodeURIComponent(id) + "/read", { method: "POST" }).catch(() => {}); } }
    await loadAttachments(id);
  } catch (error) { if (!silent) notify(error.message); $("sync-state").textContent = "Unable to sync"; }
}
async function searchUsers() {
  const query = $("search-user").value.trim(); $("user-results").replaceChildren();
  if (query.length < 2) { notify("Enter at least 2 characters to search."); return; }
  const button = $("search-button"); button.disabled = true;
  try {
    const users = await api("/api/users?q=" + encodeURIComponent(query));
    const results = $("user-results");
    if (!users.length) { const note = document.createElement("span"); note.className = "subtle"; note.textContent = "No matching users found."; results.append(note); return; }
    for (const user of users) { const item = document.createElement("button"); item.type = "button"; item.className = "user-result"; item.textContent = "Start chat with @" + user.username; item.addEventListener("click", () => void startConversation(user.username)); results.append(item); }
  } catch (error) { notify(error.message); }
  finally { button.disabled = false; }
}
async function startConversation(username) {
  try {
    const result = await api("/api/conversations", { method: "POST", body: JSON.stringify({ username }) });
    $("user-results").replaceChildren(); $("search-user").value = "";
    await loadConversations();
    let conversation = conversations.find(c => c.id === result.id);
    if (!conversation) { conversation = { id: result.id, username, last_message: "" }; conversations.unshift(conversation); renderConversations(); }
    await selectConversation(conversation);
  } catch (error) { notify(error.message); }
}
$("search-button").addEventListener("click", () => void searchUsers());
$("search-user").addEventListener("keydown", event => { if (event.key === "Enter") { event.preventDefault(); void searchUsers(); } });
$("composer").addEventListener("submit", async event => {
  event.preventDefault(); if (!activeConversation) return;
  const input = $("message-input"); const body = input.value.trim(); if (!body) return;
  const button = $("send-button"); button.disabled = true;
  try {
    await api("/api/conversations/" + encodeURIComponent(activeConversation.id) + "/messages", { method: "POST", body: JSON.stringify({ body }) });
    input.value = ""; await loadMessages(); await loadConversations(true); input.focus();
  } catch (error) { notify(error.message); }
  finally { button.disabled = false; }
});

$("attach-button").addEventListener("click", () => $("attachment-file").click());
$("attachment-file").addEventListener("change", async () => {
  const picker = $("attachment-file");
  const file = picker.files && picker.files[0];
  if (!file || !activeConversation) return;
  if (file.size > 25 * 1024 * 1024) { notify("Files must be 25 MB or smaller."); picker.value = ""; return; }
  const button = $("attach-button");
  button.disabled = true;
  button.textContent = "…";
  try {
    const form = new FormData();
    form.append("file", file);
    const response = await fetch("/api/conversations/" + encodeURIComponent(activeConversation.id) + "/attachments", {
      method: "POST", credentials: "same-origin", body: form
    });
    const raw = await response.text();
    let result = {};
    try { result = raw ? JSON.parse(raw) : {}; } catch { result = {}; }
    if (!response.ok) throw new Error(result.error || "Upload failed (" + response.status + ")");
    await loadMessages();
    notify("File uploaded.");
  } catch (error) { notify(error.message); }
  finally { picker.value = ""; button.disabled = false; button.textContent = "＋"; }
});

setMode("login");
void checkSession();
