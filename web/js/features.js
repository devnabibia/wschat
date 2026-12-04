const featureAPI = async (path, options = {}) => {
  const response = await fetch(path, {
    credentials: "same-origin",
    ...options,
    headers: { ...(options.body ? { "Content-Type": "application/json" } : {}), ...(options.headers || {}) }
  });
  const raw = await response.text();
  let data = {};
  try { data = raw ? JSON.parse(raw) : {}; } catch { data = { error: raw || "Unexpected response" }; }
  if (!response.ok) throw new Error(data.error || "Request failed (" + response.status + ")");
  return data;
};

const featureStyle = document.createElement("style");
featureStyle.textContent = `
  .feature-bar{display:flex;flex-wrap:wrap;gap:8px;padding:12px 0}
  .feature-bar button,.feature-panel button{font-size:12px;padding:9px 12px}
  .feature-panel{background:#fff;border:1px solid #e8eaf2;border-radius:15px;padding:15px;margin:0 0 14px}
  .feature-panel h3{font-size:15px;margin:0 0 10px}
  .feature-grid{display:grid;grid-template-columns:repeat(auto-fit,minmax(190px,1fr));gap:9px}
  .feature-panel input{margin:4px 0 8px}
  .feature-row{display:flex;gap:8px;align-items:center;flex-wrap:wrap;margin:8px 0}
  .feature-row img{width:42px;height:42px;border-radius:50%;object-fit:cover;background:#eee}
  .feature-list{display:grid;gap:6px;margin-top:8px}
  .feature-item{display:flex;justify-content:space-between;gap:8px;align-items:center;background:#f5f6fc;border-radius:10px;padding:8px 10px;font-size:12px}
  .feature-muted{color:#7b8197;font-size:12px}
  .feature-chat{background:#f8f9fd;border:1px solid #e8eaf2;border-radius:12px;padding:12px;margin-top:10px}
  .feature-messages{max-height:260px;overflow:auto;display:flex;flex-direction:column;gap:8px;margin:10px 0}
  .feature-message{background:#fff;border-radius:10px;padding:8px 10px;font-size:13px;overflow-wrap:anywhere}
  .feature-error{color:#c33;font-size:12px;min-height:16px}
`;
document.head.append(featureStyle);

const appView = document.getElementById("app-view");
const featureBar = document.createElement("div");
featureBar.className = "feature-bar hidden";
featureBar.innerHTML = `
  <button type="button" id="profile-open">Edit profile</button>
  <button type="button" id="groups-open">Group chats</button>
  <button type="button" id="notifications-enable">Enable notifications</button>
  <button type="button" id="account-delete-open" style="background:#b83e50">Delete account</button>
`;
const featureArea = document.createElement("section");
featureArea.id = "feature-area";
featureArea.className = "feature-panel hidden";
appView?.parentNode?.insertBefore(featureBar, appView);
appView?.parentNode?.insertBefore(featureArea, appView);

let featureAccount = null;
let groupPoll = null;
let groupSocket = null;
let groupReconnect = null;
let notificationPoll = null;
let seenNotificationIDs = new Set();
let activeGroupID = null;

const featureError = (message) => {
  const el = featureArea.querySelector(".feature-error");
  if (el) el.textContent = message || "";
};
const showFeature = (html) => {
  featureArea.innerHTML = html;
  featureArea.classList.remove("hidden");
};
const hideFeature = () => {
  featureArea.classList.add("hidden");
  clearInterval(groupPoll);
  clearTimeout(groupReconnect);
  groupPoll = null;
  groupReconnect = null;
  if (groupSocket) { groupSocket.onclose = null; groupSocket.close(); groupSocket = null; }
  activeGroupID = null;
};

async function loadProfilePanel() {
  try {
    const profile = await featureAPI("/api/profile");
    featureAccount = profile;
    showFeature(`
      <h3>Your profile</h3>
      <div class="feature-row"><img id="profile-preview" alt="Profile picture" src="${profile.avatar_url || ""}" onerror="this.style.visibility='hidden'"><span class="feature-muted">@${escapeFeatureText(profile.username)}</span></div>
      <label class="feature-muted" for="profile-display-name">Display name</label>
      <input id="profile-display-name" maxlength="50" placeholder="Your name" value="${escapeFeatureAttr(profile.display_name || "")}">
      <label class="feature-muted" for="profile-avatar-url">Profile picture HTTPS URL</label>
      <input id="profile-avatar-url" type="url" placeholder="https://…" value="${escapeFeatureAttr(profile.avatar_url || "")}">
      <div class="feature-row"><button id="profile-save" type="button">Save profile</button><button id="feature-close" type="button" style="background:#858ba0">Close</button></div>
      <div class="feature-error" role="alert"></div>
    `);
    featureArea.querySelector("#profile-avatar-url").addEventListener("input", e => {
      const img = featureArea.querySelector("#profile-preview");
      img.src = e.target.value;
      img.style.visibility = "visible";
    });
    featureArea.querySelector("#profile-save").addEventListener("click", async () => {
      try {
        await featureAPI("/api/profile", {method:"PUT", body:JSON.stringify({
          display_name:featureArea.querySelector("#profile-display-name").value,
          avatar_url:featureArea.querySelector("#profile-avatar-url").value
        })});
        notifyFeature("Profile saved.");
      } catch (error) { featureError(error.message); }
    });
    featureArea.querySelector("#feature-close").addEventListener("click", hideFeature);
  } catch (error) { notifyFeature(error.message); }
}

async function loadGroupsPanel() {
  try {
    const groups = await featureAPI("/api/groups");
    showFeature(`
      <h3>Group chats</h3>
      <div class="feature-grid">
        <div><input id="group-title" maxlength="60" placeholder="Group name">
          <input id="group-members" placeholder="Usernames, separated by commas">
          <button id="group-create" type="button">Create group</button>
        </div>
        <div><div class="feature-muted">Your groups</div><div class="feature-list" id="groups-list"></div></div>
      </div>
      <div id="group-chat" class="feature-chat hidden"></div>
      <div class="feature-error" role="alert"></div>
      <div class="feature-row"><button id="feature-close" type="button" style="background:#858ba0">Close</button></div>
    `);
    const list = featureArea.querySelector("#groups-list");
    if (!groups.length) list.textContent = "No groups yet.";
    for (const group of groups) {
      const button = document.createElement("button");
      button.type = "button";
      button.style.textAlign = "left";
      button.textContent = group.title + " · " + group.member_count + " members";
      button.addEventListener("click", () => openGroupChat(group));
      list.append(button);
    }
    featureArea.querySelector("#group-create").addEventListener("click", async () => {
      const title = featureArea.querySelector("#group-title").value.trim();
      const usernames = featureArea.querySelector("#group-members").value.split(",").map(v=>v.trim()).filter(Boolean);
      try {
        await featureAPI("/api/groups", {method:"POST",body:JSON.stringify({title,usernames})});
        await loadGroupsPanel();
        notifyFeature("Group created.");
      } catch (error) { featureError(error.message); }
    });
    featureArea.querySelector("#feature-close").addEventListener("click", hideFeature);
  } catch (error) { notifyFeature(error.message); }
}

async function openGroupChat(group) {
  activeGroupID = group.id;
  const chat = featureArea.querySelector("#group-chat");
  chat.classList.remove("hidden");
  chat.innerHTML = `
    <strong>${escapeFeatureText(group.title)}</strong>
    <div class="feature-muted">${group.member_count} members</div>
    <div class="feature-messages" id="group-messages"></div>
    <div class="feature-row"><input id="group-message-input" maxlength="4000" placeholder="Message the group"><button id="group-send" type="button">Send</button></div>
    <div class="feature-row"><input id="group-add-user" maxlength="32" placeholder="Add username (admins)"><button id="group-add" type="button">Add member</button></div>
  `;
  const appendGroupMessage = (sender, body) => {
    const box = chat.querySelector("#group-messages");
    if (!box) return;
    const item = document.createElement("div");
    item.className = "feature-message";
    item.textContent = "@" + sender + ": " + body;
    box.append(item);
    box.scrollTop = box.scrollHeight;
  };
  const connectGroupSocket = () => {
    if (activeGroupID !== group.id) return;
    const scheme = location.protocol === "https:" ? "wss:" : "ws:";
    const socket = new WebSocket(scheme + "//" + location.host + "/ws");
    groupSocket = socket;
    socket.addEventListener("open", () => {
      if (activeGroupID === group.id && groupSocket === socket) {
        socket.send(JSON.stringify({type:"subscribe", topic:"dm:" + group.id}));
      }
    });
    socket.addEventListener("message", event => {
      if (activeGroupID !== group.id || groupSocket !== socket) return;
      let message;
      try { message = JSON.parse(event.data); } catch { return; }
      if (message.type !== "message" || message.topic !== "dm:" + group.id) return;
      let body = message.data;
      try { body = JSON.parse(body); } catch { /* keep plain text */ }
      appendGroupMessage(message.from || "member", String(body ?? ""));
    });
    socket.addEventListener("close", () => {
      if (groupSocket === socket) groupSocket = null;
      if (activeGroupID === group.id) groupReconnect = setTimeout(connectGroupSocket, 2000);
    });
  };
  connectGroupSocket();
  const refresh = async () => {
    if (activeGroupID !== group.id) return;
    try {
      const messages = await featureAPI("/api/conversations/" + group.id + "/messages");
      const box = chat.querySelector("#group-messages");
      box.replaceChildren();
      for (const message of messages) {
        const item = document.createElement("div");
        item.className = "feature-message";
        item.textContent = "@" + message.sender + ": " + message.body;
        box.append(item);
      }
      box.scrollTop = box.scrollHeight;
    } catch (error) { featureError(error.message); }
  };
  const send = async () => {
    const input = chat.querySelector("#group-message-input");
    const body = input.value.trim();
    if (!body) return;
    try {
      await featureAPI("/api/conversations/" + group.id + "/messages", {method:"POST",body:JSON.stringify({body})});
      input.value = "";
    } catch (error) { featureError(error.message); }
  };
  chat.querySelector("#group-send").addEventListener("click", send);
  chat.querySelector("#group-message-input").addEventListener("keydown", e => { if(e.key==="Enter"){e.preventDefault();void send();} });
  chat.querySelector("#group-add").addEventListener("click", async () => {
    const username = chat.querySelector("#group-add-user").value.trim();
    try {
      await featureAPI("/api/groups/" + group.id + "/members", {method:"POST",body:JSON.stringify({username})});
      chat.querySelector("#group-add-user").value = "";
      notifyFeature("Member added.");
    } catch (error) { featureError(error.message); }
  });
  await refresh();
  clearInterval(groupPoll);
  groupPoll = setInterval(refresh, 1000);
}

async function pollNotifications() {
  try {
    const notifications = await featureAPI("/api/notifications");
    for (const item of notifications) {
      if (seenNotificationIDs.has(item.id)) continue;
      seenNotificationIDs.add(item.id);
      if (item.actor === featureAccount?.username) continue;
      const title = item.kind === "group_invite" ? "Added to a WSChat group" : "New WSChat message";
      const detail = item.payload?.title || item.payload?.preview || (item.actor ? "@" + item.actor : "You have a new notification");
      if ("Notification" in window && Notification.permission === "granted" && document.hidden) {
        new Notification(title, {body:detail,tag:"wschat-" + item.id});
      } else if (!document.hidden) {
        notifyFeature(title + (item.actor ? " from @" + item.actor : "") + ": " + detail);
      }
      await featureAPI("/api/notifications/" + item.id + "/read", {method:"POST"});
    }
    if (seenNotificationIDs.size > 500) seenNotificationIDs = new Set([...seenNotificationIDs].slice(-250));
  } catch { /* sign-out or a temporary network issue */ }
}
function escapeFeatureText(value) {
  const el = document.createElement("span"); el.textContent = String(value ?? ""); return el.innerHTML;
}
function escapeFeatureAttr(value) { return escapeFeatureText(value).replace(/"/g,"&quot;"); }
function notifyFeature(message) {
  const toast = document.getElementById("toast");
  if (toast) { toast.textContent = message; toast.classList.remove("hidden"); setTimeout(()=>toast.classList.add("hidden"),2600); }
}

document.getElementById("profile-open")?.addEventListener("click", () => void loadProfilePanel());
document.getElementById("groups-open")?.addEventListener("click", () => void loadGroupsPanel());
function decodeVapidKey(value) {
  const padded = value + "=".repeat((4 - value.length % 4) % 4);
  const raw = atob(padded.replace(/-/g, "+").replace(/_/g, "/"));
  return Uint8Array.from(raw, char => char.charCodeAt(0));
}

document.getElementById("notifications-enable")?.addEventListener("click", async () => {
  const button = document.getElementById("notifications-enable");
  if (!("Notification" in window) || !("serviceWorker" in navigator) || !("PushManager" in window)) {
    notifyFeature("This browser does not support background push notifications.");
    return;
  }
  button.disabled = true;
  try {
    const permission = await Notification.requestPermission();
    if (permission !== "granted") {
      notifyFeature("Notification permission was not granted.");
      return;
    }
    const config = await featureAPI("/api/push/key");
    const registration = await navigator.serviceWorker.ready;
    let subscription = await registration.pushManager.getSubscription();
    if (!subscription) {
      subscription = await registration.pushManager.subscribe({
        userVisibleOnly: true,
        applicationServerKey: decodeVapidKey(config.public_key)
      });
    }
    await featureAPI("/api/push/subscription", {
      method: "POST",
      body: JSON.stringify(subscription)
    });
    notifyFeature("Background notification subscription saved on this account.");
  } catch (error) {
    notifyFeature(error.message || "Could not enable push notifications.");
  } finally {
    button.disabled = false;
  }
});
document.getElementById("account-delete-open")?.addEventListener("click", () => {
  showFeature(`
    <h3>Delete your account</h3>
    <p class="feature-muted">This permanently deletes your account, sessions, profile, notifications and messages associated with your account. This cannot be undone.</p>
    <input id="delete-password" type="password" autocomplete="current-password" placeholder="Confirm your password">
    <div class="feature-row"><button id="account-delete-confirm" type="button" style="background:#b83e50">Permanently delete account</button><button id="feature-close" type="button" style="background:#858ba0">Cancel</button></div>
    <div class="feature-error" role="alert"></div>
  `);
  featureArea.querySelector("#feature-close").addEventListener("click",hideFeature);
  featureArea.querySelector("#account-delete-confirm").addEventListener("click",async()=>{
    if(!confirm("Permanently delete your WSChat account?")) return;
    try {
      await featureAPI("/api/account",{method:"DELETE",body:JSON.stringify({password:featureArea.querySelector("#delete-password").value})});
      location.reload();
    } catch(error) { featureError(error.message); }
  });
});

async function watchFeatureSession() {
  try {
    featureAccount = await featureAPI("/api/profile");
    featureBar.classList.remove("hidden");
    const accountLabel = document.getElementById("account-label");
    if (accountLabel) {
      accountLabel.replaceChildren();
      if (featureAccount.avatar_url) {
        const avatar = document.createElement("img");
        avatar.src = featureAccount.avatar_url;
        avatar.alt = "Your profile picture";
        avatar.style.cssText = "width:26px;height:26px;border-radius:50%;object-fit:cover;vertical-align:middle;margin-right:7px";
        accountLabel.append(avatar);
      }
      const label = document.createElement("span");
      label.textContent = featureAccount.display_name || ("@" + featureAccount.username);
      accountLabel.append(label);
    }
    clearInterval(notificationPoll);
    await pollNotifications();
    notificationPoll = setInterval(pollNotifications, 12000);
  } catch {
    clearInterval(notificationPoll);
    featureBar.classList.add("hidden");
    hideFeature();
    featureAccount = null;
  }
}
watchFeatureSession();
setInterval(watchFeatureSession, 15000);
