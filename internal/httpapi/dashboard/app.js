"use strict";

const byID = (id) => document.getElementById(id);
const state = {
  token: "", projects: [], environments: [], project: "", environment: "",
  page: "flags", historyID: "", historyBefore: 0, load: 0,
};
const pages = {
  flags: ["Feature flags", "Manage flag defaults, targeting rules, and gradual releases."],
  history: ["Change history", "Inspect recorded flag changes and restore an earlier state."],
  tokens: ["SDK tokens", "Manage read access for applications in this environment."],
};
const flagPath = (id) => "/flags/" + encodeURIComponent(id);
const envPath = (id) => "/environments/" + encodeURIComponent(id);
const projectPath = (id) => "/projects/" + encodeURIComponent(id);
const date = new Intl.DateTimeFormat(undefined, {dateStyle: "medium", timeStyle: "short"});

function el(tag, options = {}, ...children) {
  const node = document.createElement(tag);
  for (const [key, value] of Object.entries(options)) {
    if (key in node) node[key] = value;
    else node.setAttribute(key, value);
  }
  node.append(...children);
  return node;
}

function button(text, action, className = "button") {
  const node = el("button", {className, type: "button"}, text);
  node.addEventListener("click", action);
  return node;
}

function message(id, text) {
  const node = byID(id);
  node.textContent = text;
  node.hidden = !text;
}

async function api(path, method = "GET", body, token = state.token) {
  const headers = {Authorization: "Bearer " + token};
  const options = {method, headers, cache: "no-store", redirect: "error", credentials: "omit"};
  if (body !== undefined) {
    headers["Content-Type"] = "application/json";
    options.body = JSON.stringify(body);
  }
  let response;
  try {
    response = await fetch("/api/v1" + path, options);
  } catch {
    throw new Error("Cannot reach the Flagship server. Check your connection and try again.");
  }
  if (response.status === 401 && state.token && token === state.token) {
    signOut("Your operator token was rejected. Sign in again.");
  }
  if (!response.ok) {
    const payload = await response.json().catch(() => null);
    throw new Error(payload?.error?.message || "Request failed (" + response.status + ").");
  }
  if (response.status !== 204) return response.json();
}

function signOut(reason = "") {
  Object.assign(state, {
    token: "", projects: [], environments: [], project: "", environment: "",
    page: "flags", historyID: "", historyBefore: 0, load: state.load + 1,
  });
  byID("dialog").close();
  byID("dialog-body").replaceChildren();
  byID("page").replaceChildren();
  byID("environments").replaceChildren();
  byID("project").replaceChildren();
  byID("console").hidden = true;
  byID("login").hidden = false;
  message("notice", "");
  message("load-error", "");
  message("login-error", reason);
  byID("token").focus();
}

function startLoad() {
  const page = byID("page");
  page.setAttribute("aria-busy", "true");
  page.replaceChildren(el("p", {className: "empty", role: "status"}, "Loading…"));
  message("load-error", "");
  return ++state.load;
}

function finishLoad(load, ...content) {
  if (load !== state.load) return;
  const page = byID("page");
  page.replaceChildren(...content);
  page.setAttribute("aria-busy", "false");
}

function failLoad(load, error) {
  if (load !== state.load) return;
  finishLoad(load);
  message("load-error", error.message);
}

async function loadWorkspace(projects, project = state.project, environment = state.environment) {
  const load = startLoad();
  try {
    projects ??= await api("/projects");
    if (load !== state.load) return;
    const selected = projects.find((item) => item.id === project) ?? projects[0];
    const environments = selected ? await api(projectPath(selected.id) + "/environments") : [];
    if (load !== state.load) return;
    state.projects = projects;
    if (state.project !== (selected?.id ?? "")) clearHistory();
    state.project = selected?.id ?? "";
    state.environments = environments;
    const selectedEnv = environments.find((item) => item.id === environment) ?? environments[0];
    state.environment = selectedEnv?.id ?? "";
    await loadPage();
  } catch (error) {
    failLoad(load, error);
  }
}

function clearHistory() {
  state.historyID = "";
  state.historyBefore = 0;
}

function renderNavigation() {
  const project = state.projects.find((item) => item.id === state.project);
  const environment = state.environments.find((item) => item.id === state.environment);
  const select = byID("project");
  select.replaceChildren(...state.projects.map((item) => el("option", {value: item.id}, item.name)));
  if (!project) select.append(el("option", {value: ""}, "No projects"));
  select.value = state.project;
  select.disabled = !state.projects.length;
  byID("new-environment").disabled = !project;
  byID("project-name").textContent = project?.name ?? "Workspace";
  byID("environment-name").textContent = environment?.name ?? "Overview";
  byID("hero-context").textContent = environment?.name ?? project?.name ?? "Workspace";
  byID("environments").replaceChildren(...state.environments.map((item) => {
    const node = button("", () => {
      state.environment = item.id;
      clearHistory();
      message("notice", "");
      void loadPage();
    }, "nav-button");
    if (item.id === state.environment) node.setAttribute("aria-current", "true");
    node.append(el("span", {className: "env-dot", "aria-hidden": "true"}), item.name);
    return node;
  }));
  if (!state.environments.length) {
    byID("environments").append(el("p", {className: "nav-note"}, "No environments"));
  }
  document.querySelectorAll("[data-page]").forEach((node) => {
    if (node.dataset.page === state.page) node.setAttribute("aria-current", "page");
    else node.removeAttribute("aria-current");
  });
  const [title, description] = pages[state.page];
  byID("page-title").textContent = title;
  byID("page-description").textContent = description;
}

function empty(title, detail, action) {
  const node = el("div", {className: "empty"}, el("h3", {}, title), el("p", {}, detail));
  if (action) node.append(action);
  return node;
}

async function loadPage() {
  const load = startLoad();
  renderNavigation();
  if (!state.project) {
    finishLoad(load, empty("Create your first project", "Projects group the environments for an application.",
      button("New project", () => createContainer("project"), "button primary")));
    return;
  }
  if (!state.environment) {
    finishLoad(load, empty("Create an environment", "Use an environment to manage a distinct configuration, such as production or staging.",
      button("New environment", () => createContainer("environment"), "button primary")));
    return;
  }
  const path = envPath(state.environment);
  try {
    switch (state.page) {
      case "flags": {
        const flags = await api(path + "/flags");
        if (load === state.load) finishLoad(load, ...flagList(flags));
        break;
      }
      case "history": {
        const flags = await api(path + "/flags");
        if (load !== state.load) return;
        const id = state.historyID || flags[0]?.id || "";
        const query = state.historyBefore ? "?before_version=" + state.historyBefore : "";
        const changes = id ? await api(flagPath(id) + "/history" + query) : [];
        if (load === state.load) {
          state.historyID = id;
          finishLoad(load, ...historyList(flags, changes));
        }
        break;
      }
      case "tokens": {
        const tokens = await api(path + "/sdk-tokens");
        if (load === state.load) finishLoad(load, ...tokenList(tokens));
        break;
      }
    }
  } catch (error) {
    failLoad(load, error);
  }
}

function table(headings, rows) {
  const header = el("thead", {role: "rowgroup"}, el("tr", {role: "row"},
    ...headings.map((name) => el("th", {scope: "col", role: "columnheader"}, name))));
  const body = el("tbody", {role: "rowgroup"}, ...rows.map((row) =>
    el("tr", {role: "row"}, ...row.map((cell, i) => el("td", {role: "cell", "data-label": headings[i]}, cell)))));
  return el("div", {className: "table-shell", tabIndex: 0, role: "region", "aria-label": headings[0] + " table"},
    el("table", {role: "table"}, header, body));
}

function sectionTop(title, ...actions) {
  return el("div", {className: "section-top"}, el("h2", {}, title), el("div", {className: "section-actions"}, ...actions));
}

function flagList(flags) {
  const stats = [
    ["Total flags", flags.length],
    ["Default enabled", flags.filter((flag) => flag.enabled).length],
    ["With rollout", flags.filter((flag) => flag.rollout_percent != null).length],
  ];
  const summary = el("div", {className: "stats"}, ...stats.map(([caption, count]) =>
    el("div", {className: "stat"}, el("span", {className: "caption"}, caption), el("span", {className: "value"}, count))));
  const results = el("div");
  const search = el("input", {className: "search", type: "search", placeholder: "Search flags…", "aria-label": "Search flags"});
  search.disabled = !flags.length;
  const renderResults = () => {
    const query = search.value.trim().toLowerCase();
    const matches = flags.filter((flag) => [flag.name, flag.key].some((text) => text.toLowerCase().includes(query)));
    if (!matches.length) {
      results.replaceChildren(flags.length
        ? empty("No matching flags", "Try a different name or key.")
        : empty("No flags yet", "Create a flag to control a feature in this environment."));
      return;
    }
    results.replaceChildren(table(["Flag", "Default", "Rollout", "Rules", "Actions"], matches.map((flag) => [
      el("div", {}, button(flag.name, () => editFlag(flag), "flag-name"), el("code", {className: "flag-key"}, flag.key)),
      el("span", {className: flag.enabled ? "pill enabled" : "pill"}, el("span", {className: "status-dot", "aria-hidden": "true"}), flag.enabled ? "Enabled" : "Disabled"),
      flag.rollout_percent == null ? "—" : el("span", {className: "meter"},
        el("progress", {max: 100, value: flag.rollout_percent, "aria-label": "Rollout percentage"}), flag.rollout_percent + "%"),
      String(flag.rules?.length ?? 0),
      button("History", () => showHistory(flag.id), "button small quiet"),
    ])));
  };
  search.addEventListener("input", renderResults);
  renderResults();
  return [summary, sectionTop("Flags", search, button("+ New flag", () => editFlag(), "button primary")), results];
}

function showHistory(id) {
  state.page = "history";
  state.historyID = id;
  state.historyBefore = 0;
  void loadPage();
}

function field(label, input) {
  return el("label", {className: "field"}, el("span", {}, label), input);
}

function openDialog(title, content) {
  byID("dialog-title").textContent = title;
  byID("dialog-body").replaceChildren(content);
  if (!byID("dialog").open) byID("dialog").showModal();
  byID("dialog-body").querySelector("input, button")?.focus();
}

function openForm(title, fields, label, submit, {danger = false, secondary} = {}) {
  const error = el("p", {role: "alert", className: "form-error", hidden: true});
  const save = el("button", {className: danger ? "button danger" : "button primary", type: "submit"}, label);
  const cancel = button("Cancel", () => byID("dialog").close());
  const actions = el("div", {className: "form-actions"});
  if (secondary) actions.append(secondary);
  actions.append(cancel, save);
  const form = el("form", {}, ...fields, error, actions);
  form.addEventListener("submit", async (event) => {
    event.preventDefault();
    if (save.disabled) return;
    error.hidden = true;
    save.disabled = true;
    cancel.disabled = true;
    if (secondary) secondary.disabled = true;
    byID("close-dialog").disabled = true;
    try {
      await submit();
    } catch (failure) {
      error.textContent = failure.message;
      error.hidden = false;
    } finally {
      save.disabled = false;
      cancel.disabled = false;
      if (secondary) secondary.disabled = false;
      byID("close-dialog").disabled = false;
    }
  });
  openDialog(title, form);
}

function createContainer(kind) {
  const isProject = kind === "project";
  const parent = state.project;
  const name = el("input", {required: true, autocomplete: "off"});
  const key = el("input", {required: true, spellcheck: false, autocomplete: "off"});
  const description = el("textarea", {rows: 3});
  const fields = [field("Name", name), field("Key", key)];
  if (isProject) fields.push(field("Description (optional)", description));
  openForm("New " + kind, fields, "Create " + kind, async () => {
    const body = {name: name.value, key: key.value};
    if (isProject) body.description = description.value;
    const created = await api(isProject ? "/projects" : projectPath(parent) + "/environments", "POST", body);
    byID("dialog").close();
    state.page = "flags";
    clearHistory();
    message("notice", created.name + " created.");
    await loadWorkspace(undefined, isProject ? created.id : parent, isProject ? "" : created.id);
  });
}

function ruleEditor(initial) {
  const list = el("div", {className: "rule-list"});
  const entries = new Map();
  function add(rule = {attribute: "", equals: "", enabled: true}) {
    const attribute = el("input", {required: true, value: rule.attribute});
    const equals = el("input", {value: rule.equals});
    const enabled = el("select", {}, el("option", {value: "true"}, "Enabled"), el("option", {value: "false"}, "Disabled"));
    enabled.value = String(rule.enabled);
    const row = el("div", {className: "rule"});
    const move = (up) => {
      const sibling = up ? row.previousElementSibling : row.nextElementSibling;
      if (sibling) {
        if (up) list.insertBefore(row, sibling);
        else list.insertBefore(sibling, row);
      }
    };
    row.append(el("div", {className: "rule-fields"}, field("Attribute", attribute), field("Equals", equals), field("Result", enabled)),
      el("div", {className: "rule-actions"},
        button("Move up", () => move(true), "button small"),
        button("Move down", () => move(false), "button small"),
        button("Remove", () => { entries.delete(row); row.remove(); }, "button small")));
    entries.set(row, () => ({attribute: attribute.value, equals: equals.value, enabled: enabled.value === "true"}));
    list.append(row);
    return attribute;
  }
  initial.forEach((rule) => add(rule));
  return {
    node: el("fieldset", {}, el("legend", {}, "Targeting rules"),
      el("p", {className: "help"}, "The first exact attribute match wins."), list,
      el("div", {}, button("+ Add rule", () => add().focus(), "button small"))),
    value: () => Array.from(list.children, (row) => entries.get(row)()),
  };
}

function editFlag(flag) {
  const environment = state.environment;
  const name = el("input", {required: true, value: flag?.name ?? ""});
  const key = el("input", {required: true, value: flag?.key ?? "", readOnly: Boolean(flag), spellcheck: false});
  const description = el("textarea", {rows: 2, value: flag?.description ?? ""});
  const enabled = el("input", {type: "checkbox", checked: flag?.enabled ?? false});
  const rollout = el("input", {type: "number", min: 0, max: 100, step: 1, value: flag?.rollout_percent ?? ""});
  const rules = ruleEditor(flag?.rules ?? []);
  const fields = [field("Name", name), field("Key", key), field("Description (optional)", description),
    el("label", {className: "check"}, enabled, "Enabled by default"),
    field("Rollout percentage (optional)", rollout),
    el("p", {className: "help"}, "Leave blank to use the default when no rule matches. Enter 0–100 to bucket identified subjects."), rules.node];
  if (flag) fields.push(el("p", {className: "help"}, "Flag ID ", el("code", {}, flag.id)));
  const remove = flag ? button("Delete flag", () => confirmAction("Delete " + flag.name,
    "The flag will be removed from this environment. Its history can still be opened by flag ID.", "Delete flag", async () => {
      await api(flagPath(flag.id), "DELETE");
      byID("dialog").close();
      message("notice", flag.name + " deleted.");
      showHistory(flag.id);
    }, true), "button danger left") : null;
  openForm(flag ? "Edit " + flag.name : "New flag", fields, flag ? "Save changes" : "Create flag", async () => {
    const body = {
      name: name.value, description: description.value, enabled: enabled.checked,
      rollout_percent: rollout.value === "" ? null : rollout.valueAsNumber, rules: rules.value(),
    };
    if (!flag) body.key = key.value;
    const saved = await api(flag ? flagPath(flag.id) : envPath(environment) + "/flags", flag ? "PATCH" : "POST", body);
    byID("dialog").close();
    message("notice", saved.name + (flag ? " updated." : " created."));
    await loadPage();
  }, {secondary: remove});
}

function confirmAction(title, detail, label, action, danger = false) {
  openForm(title, [el("p", {className: "help"}, detail)], label, action, {danger});
}

function historyList(flags, changes) {
  const id = state.historyID;
  const select = el("select", {"aria-label": "Select a flag"},
    el("option", {value: ""}, "Select a flag"), ...flags.map((flag) => el("option", {value: flag.id}, flag.name)));
  select.value = flags.some((flag) => flag.id === id) ? id : "";
  select.addEventListener("change", () => { if (select.value) showHistory(select.value); });
  const lookup = el("input", {value: id, required: true, placeholder: "Paste a flag ID", spellcheck: false});
  const find = el("form", {className: "inline-form"}, field("Look up a flag by ID", lookup),
    el("button", {type: "submit", className: "button"}, "View history"));
  find.addEventListener("submit", (event) => {
    event.preventDefault();
    if (lookup.value.trim()) showHistory(lookup.value.trim());
  });
  const list = el("div", {className: "history-list"});
  const labels = {flag_created: "Created", flag_updated: "Updated", flag_deleted: "Deleted", rollback: "Rolled back"};
  for (const change of changes) {
    const before = change.before;
    const after = change.after;
    const showState = (title, flag) => el("div", {}, el("h3", {}, title), el("pre", {}, flag ? JSON.stringify({
      name: flag.name, description: flag.description, enabled: flag.enabled,
      rollout_percent: flag.rollout_percent ?? null, rules: flag.rules ?? [], flag_version: flag.version,
    }, null, 2) : "Flag absent"));
    const rollback = button("Roll back", () => confirmAction("Roll back version " + change.config_version,
      before ? "Restore the full flag state before this change, replacing subsequent edits to the flag." :
        "The flag was absent before this change. Rolling back will delete it if it is present.",
      "Roll back", async () => {
        const result = await api(flagPath(id) + "/rollback", "POST", {config_version: change.config_version});
        byID("dialog").close();
        state.historyBefore = 0;
        message("notice", "Rollback recorded as configuration version " + result.config_version + ".");
        await loadPage();
      }, !before), "button small");
    list.append(el("details", {className: "history-entry"}, el("summary", {},
      el("strong", {}, (after ?? before).name + " · " + labels[change.operation]),
      el("small", {}, "v" + change.config_version + " · " + date.format(new Date(change.changed_at)))),
      el("div", {className: "history-detail"},
        el("p", {className: "help"}, "Actor: " + change.actor + (change.rollback_of ? " · Rolled back v" + change.rollback_of : "")),
        el("div", {className: "history-states"}, showState("Before", before), showState("After", after)),
        el("div", {}, rollback))));
  }
  if (!changes.length) list.append(empty("No recorded changes", "Choose a flag or look up the ID of a deleted flag."));
  const paging = el("div", {className: "section-actions"});
  if (state.historyBefore) paging.append(button("Latest", () => showHistory(id)));
  if (changes.length === 50) paging.append(button("Older changes", () => {
    state.historyBefore = changes.at(-1).config_version;
    void loadPage();
  }));
  if (paging.childElementCount) list.append(paging);
  return [sectionTop("Audit log", select), find, list];
}

function tokenList(tokens) {
  const path = envPath(state.environment) + "/sdk-tokens";
  const issue = () => {
    const name = el("input", {required: true});
    openForm("Issue SDK token", [field("Name", name)], "Issue token", async () => {
      const result = await api(path, "POST", {name: name.value});
      const token = el("input", {readOnly: true, value: result.token});
      openDialog("SDK token issued", el("div", {className: "history-detail"},
        el("p", {className: "help"}, "Copy this token now. The server only shows it once."),
        field("SDK token", token),
        el("div", {className: "section-actions"}, button("Select token", () => { token.focus(); token.select(); }))));
      token.select();
      await loadPage();
    });
  };
  return [sectionTop("Credentials", button("+ Issue token", issue, "button primary")),
    tokens.length ? table(["Token", "Created", "Actions"], tokens.map((token) => [
      token.name, date.format(new Date(token.created_at)),
      button("Revoke", () => confirmAction("Revoke " + token.name,
        "This token will lose access and any open SDK streams using it will close.", "Revoke token", async () => {
          await api(path + "/" + encodeURIComponent(token.id), "DELETE");
          byID("dialog").close();
          message("notice", token.name + " revoked.");
          await loadPage();
        }, true), "button small danger"),
    ])) : empty("No SDK tokens", "Issue a scoped credential to connect an SDK to this environment.")];
}

byID("login-form").addEventListener("submit", async (event) => {
  event.preventDefault();
  const input = byID("token");
  const token = input.value.trim();
  const submit = event.currentTarget.querySelector("button");
  message("login-error", "");
  submit.disabled = true;
  try {
    const projects = await api("/projects", "GET", undefined, token);
    state.token = token;
    input.value = "";
    byID("login").hidden = true;
    byID("console").hidden = false;
    byID("main").focus();
    await loadWorkspace(projects);
  } catch (error) {
    message("login-error", error.message);
  } finally {
    submit.disabled = false;
  }
});

byID("logout").addEventListener("click", () => signOut());
byID("refresh").addEventListener("click", () => { message("notice", ""); void loadWorkspace(); });
byID("new-project").addEventListener("click", () => createContainer("project"));
byID("new-environment").addEventListener("click", () => createContainer("environment"));
byID("project").addEventListener("change", (event) => {
  message("notice", "");
  clearHistory();
  void loadWorkspace(state.projects, event.target.value, "");
});
byID("close-dialog").addEventListener("click", () => byID("dialog").close());
byID("dialog").addEventListener("cancel", (event) => {
  if (byID("close-dialog").disabled) event.preventDefault();
});
byID("dialog").addEventListener("close", (event) => {
  if (!event.currentTarget.open) byID("dialog-body").replaceChildren();
});
document.querySelectorAll("[data-page]").forEach((node) => node.addEventListener("click", () => {
  state.page = node.dataset.page;
  message("notice", "");
  void loadPage();
}));
