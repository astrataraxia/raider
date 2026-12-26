// 즐겨찾기 목록을 그리고, 토글과 카테고리 이동·편집을 서버에 반영한다.
import {
  deleteFavoriteCategory,
  favoriteKey,
  listFavorites,
  readToken,
  renameFavoriteCategory,
  setFavoriteCategory,
  toggleFavorite,
} from "#favorites-api";
import {
  DEFAULT_CATEGORY,
  groupFavorites,
  removeFromList,
  renameInList,
  reorderList,
  sortCategories,
  sortCategoryItems,
} from "#favorites-model";
import { bindSidebar } from "#favorites-sidebar";
import { readJson, storageKeys, writeJson } from "#storage";

export function startFavorites() {
  const sidebar = document.getElementById("favorites-sidebar");
  const list = document.getElementById("favorites-list");
  const status = document.querySelector(".favorites-status");
  const collapse = document.querySelector(".favorites-collapse");
  const mobileToggle = document.querySelector(".favorites-mobile-toggle");
  const backdrop = document.querySelector(".favorites-backdrop");
  const pageShell = document.querySelector(".page-shell");
  const siteHeader = document.querySelector(".site-header");
  const token = readToken();
  const favorites = new Map();
  let afterWrite = null;
  let onLoaded = null;

  if (!sidebar || !list || !status || !collapse || !mobileToggle || !backdrop || !pageShell || !siteHeader || !token) {
    return {
      async refresh() {},
      setAfterWrite() {},
      setOnLoaded() {},
    };
  }

  bindSidebar({ sidebar, collapse, mobileToggle, backdrop, pageShell, siteHeader });

  function readList(key) {
    const value = readJson(key, []);
    return Array.isArray(value) ? value : [];
  }

  function bindDrop(target, className, onDrop) {
    target.addEventListener("dragover", (event) => {
      event.preventDefault();
      target.classList.add(className);
    });
    target.addEventListener("dragenter", (event) => {
      event.preventDefault();
      target.classList.add(className);
    });
    target.addEventListener("dragleave", () => {
      target.classList.remove(className);
    });
    target.addEventListener("drop", (event) => {
      event.preventDefault();
      target.classList.remove(className);
      onDrop(event);
    });
  }

  function syncToggleButtons() {
    document.querySelectorAll(".favorite-toggle").forEach((button) => {
      const card = button.closest(".stream-card");
      const favorite = favorites.has(favoriteKey(card.dataset.platform, card.dataset.channelId));
      button.classList.toggle("is-favorite", favorite);
      button.setAttribute("aria-pressed", favorite ? "true" : "false");
      button.setAttribute("aria-label", `${card.dataset.streamerName}${favorite ? " 즐겨찾기 제거" : " 즐겨찾기 추가"}`);
      button.setAttribute("title", favorite ? "즐겨찾기 제거" : "즐겨찾기 추가");
    });
  }

  function buildFavoriteItem(fav, cat) {
    const item = document.createElement("button");
    item.className = `favorite-item is-${fav.status}`;
    item.draggable = true;
    item.dataset.platform = fav.platform;
    item.dataset.channelId = fav.channelId;
    item.type = "button";
    let dragged = false;
    item.addEventListener("click", () => {
      if (dragged) {
        dragged = false;
        return;
      }
      if (fav.watchUrl) {
        window.open(fav.watchUrl, "_blank", "noopener,noreferrer");
      }
      if (fav.status === "live") {
        item.dispatchEvent(new CustomEvent("raider:feature", {
          bubbles: true,
          detail: { platform: fav.platform, channelId: fav.channelId },
        }));
      }
    });
    item.addEventListener("dragstart", (event) => {
      dragged = true;
      event.dataTransfer.setData("text/plain", JSON.stringify({
        type: "streamer",
        platform: fav.platform,
        channelId: fav.channelId,
        sourceCategory: cat,
      }));
      event.dataTransfer.effectAllowed = "move";
      item.classList.add("is-dragging");
    });
    item.addEventListener("dragend", () => {
      item.classList.remove("is-dragging");
      window.setTimeout(() => {
        dragged = false;
      }, 0);
    });

    const dot = document.createElement("span");
    dot.className = "favorite-state-dot";
    dot.setAttribute("aria-hidden", "true");
    const copy = document.createElement("span");
    copy.className = "favorite-item-copy";
    const name = document.createElement("strong");
    name.textContent = fav.streamerName;
    const state = document.createElement("span");
    state.textContent = fav.status === "live" ? "라이브" : fav.status === "delayed" ? "상태 확인 지연" : "오프라인";
    copy.append(name, state);
    item.append(dot, copy);
    if (fav.status === "live" && fav.viewerCount !== undefined && fav.viewerCount !== null) {
      const viewerSpan = document.createElement("span");
      viewerSpan.className = "favorite-viewer";
      viewerSpan.textContent = fav.viewerCount.toLocaleString();
      item.append(viewerSpan);
    }
    return item;
  }

  function buildCategoryActions(cat) {
    const actions = document.createElement("span");
    actions.className = "category-actions";

    const renameBtn = document.createElement("button");
    renameBtn.type = "button";
    renameBtn.className = "category-action-btn";
    renameBtn.textContent = "✎";
    renameBtn.title = `${cat} 이름 변경`;
    renameBtn.setAttribute("aria-label", `${cat} 카테고리 이름 변경`);
    renameBtn.addEventListener("click", (event) => {
      event.stopPropagation();
      openCategoryDialog("rename", cat);
    });

    const deleteBtn = document.createElement("button");
    deleteBtn.type = "button";
    deleteBtn.className = "category-action-btn is-danger";
    deleteBtn.textContent = "×";
    deleteBtn.title = `${cat} 삭제 (스트리머는 기본으로 이동)`;
    deleteBtn.setAttribute("aria-label", `${cat} 카테고리 삭제`);
    let confirmTimer = 0;
    const resetConfirm = () => {
      window.clearTimeout(confirmTimer);
      delete deleteBtn.dataset.confirm;
      deleteBtn.textContent = "×";
    };
    deleteBtn.addEventListener("click", (event) => {
      event.stopPropagation();
      if (deleteBtn.dataset.confirm !== "true") {
        deleteBtn.dataset.confirm = "true";
        deleteBtn.textContent = "삭제?";
        confirmTimer = window.setTimeout(resetConfirm, 3000);
        return;
      }
      resetConfirm();
      void removeCategory(cat);
    });
    deleteBtn.addEventListener("blur", resetConfirm);

    actions.append(renameBtn, deleteBtn);
    return actions;
  }

  function buildCategoryGroup(cat, items, categoriesList, collapsedCategories) {
    const isCollapsed = collapsedCategories.has(cat);
    const groupDiv = document.createElement("div");
    groupDiv.className = "favorites-category";
    groupDiv.dataset.category = cat;
    if (isCollapsed) {
      groupDiv.classList.add("is-collapsed");
    }

    const headerDiv = document.createElement("div");
    headerDiv.className = "category-header";
    headerDiv.draggable = true;
    headerDiv.dataset.category = cat;
    const toggleSpan = document.createElement("span");
    toggleSpan.className = "category-toggle-icon";
    toggleSpan.textContent = isCollapsed ? "▸" : "▾";
    const nameSpan = document.createElement("span");
    nameSpan.className = "category-name";
    nameSpan.textContent = cat;
    headerDiv.append(toggleSpan, nameSpan);
    if (cat !== DEFAULT_CATEGORY) {
      headerDiv.append(buildCategoryActions(cat));
    }

    headerDiv.addEventListener("click", () => {
      const nextCollapsed = !collapsedCategories.has(cat);
      if (nextCollapsed) {
        collapsedCategories.add(cat);
      } else {
        collapsedCategories.delete(cat);
      }
      writeJson(storageKeys.collapsedCategories, Array.from(collapsedCategories));
      groupDiv.classList.toggle("is-collapsed", nextCollapsed);
      toggleSpan.textContent = nextCollapsed ? "▸" : "▾";
    });
    headerDiv.addEventListener("dragstart", (event) => {
      event.dataTransfer.setData("text/plain", JSON.stringify({ type: "category", category: cat }));
      event.dataTransfer.effectAllowed = "move";
    });
    bindDrop(headerDiv, "category-drag-over", (event) => {
      try {
        const data = JSON.parse(event.dataTransfer.getData("text/plain") || "{}");
        if (data.type !== "category" || data.category === cat) {
          return;
        }
        const nextOrder = reorderList(categoriesList, data.category, cat);
        if (nextOrder) {
          writeJson(storageKeys.categoryOrder, nextOrder);
          render();
        }
      } catch {
        // 잘못된 드래그 데이터는 순서를 바꾸지 않는다.
      }
    });
    bindDrop(groupDiv, "drag-over", (event) => {
      try {
        const data = JSON.parse(event.dataTransfer.getData("text/plain") || "{}");
        if (data.type === "streamer" && data.sourceCategory !== cat) {
          void updateCategory(data.platform, data.channelId, cat);
        }
      } catch {
        // 잘못된 드래그 데이터는 카테고리를 바꾸지 않는다.
      }
    });

    const itemsDiv = document.createElement("div");
    itemsDiv.className = "category-items";
    if (items && items.length > 0) {
      sortCategoryItems(items).forEach((fav) => itemsDiv.append(buildFavoriteItem(fav, cat)));
    } else {
      const emptyPlaceholder = document.createElement("div");
      emptyPlaceholder.className = "favorite-item-empty-placeholder";
      emptyPlaceholder.textContent = "여기에 스트리머를 드래그하세요.";
      itemsDiv.append(emptyPlaceholder);
    }

    groupDiv.append(headerDiv, itemsDiv);
    return groupDiv;
  }

  function render() {
    syncToggleButtons();
    const customCategories = readList(storageKeys.customCategories);
    const customCategorySet = new Set(customCategories);
    if (favorites.size === 0 && customCategories.length === 0) {
      list.replaceChildren();
      status.textContent = "즐겨찾기한 방송인이 없습니다.";
      return;
    }

    status.textContent = `${favorites.size}명`;
    const { grouped, allCategories } = groupFavorites(favorites.values(), customCategories);
    const categoriesList = sortCategories(allCategories, readList(storageKeys.categoryOrder));
    const collapsedCategories = new Set(readList(storageKeys.collapsedCategories));
    const fragment = document.createDocumentFragment();

    categoriesList.forEach((cat) => {
      const items = grouped[cat];
      if ((!items || items.length === 0) && !customCategorySet.has(cat)) {
        return;
      }
      fragment.append(buildCategoryGroup(cat, items, categoriesList, collapsedCategories));
    });
    list.replaceChildren(fragment);
  }

  async function finishWrite() {
    if (afterWrite) {
      await afterWrite();
      return;
    }
    await load();
  }

  async function updateCategory(platform, channelId, newCategory) {
    try {
      await setFavoriteCategory(token, platform, channelId, newCategory);
      await finishWrite();
    } catch {
      status.textContent = "카테고리를 변경하지 못했습니다.";
    }
  }

  async function mutateCategory(apiCall, updateList, errorMessage) {
    try {
      await apiCall();
      for (const key of [storageKeys.customCategories, storageKeys.categoryOrder, storageKeys.collapsedCategories]) {
        writeJson(key, updateList(readList(key)));
      }
      await finishWrite();
    } catch {
      status.textContent = errorMessage;
    }
  }

  function renameCategory(oldCat, newCat) {
    return mutateCategory(
      () => renameFavoriteCategory(token, oldCat, newCat),
      (items) => renameInList(items, oldCat, newCat),
      "카테고리 이름을 변경하지 못했습니다.",
    );
  }

  function removeCategory(cat) {
    return mutateCategory(
      () => deleteFavoriteCategory(token, cat),
      (items) => removeFromList(items, cat),
      "카테고리를 삭제하지 못했습니다.",
    );
  }

  function bindStreamToggles() {
    document.querySelectorAll(".favorite-toggle").forEach((button) => {
      if (button.dataset.favoriteBound === "true") {
        return;
      }
      button.dataset.favoriteBound = "true";
      button.addEventListener("click", () => {
        void toggle(button);
      });
    });
  }

  async function load() {
    try {
      favorites.clear();
      (await listFavorites()).forEach((favorite) => {
        favorites.set(favoriteKey(favorite.platform, favorite.channelId), favorite);
      });
      bindStreamToggles();
      render();
    } catch {
      status.textContent = "즐겨찾기를 불러오지 못했습니다.";
    }
    if (onLoaded) {
      onLoaded();
    }
  }

  async function toggle(button) {
    const card = button.closest(".stream-card");
    const key = favoriteKey(card.dataset.platform, card.dataset.channelId);
    const removing = favorites.has(key);
    button.disabled = true;
    try {
      await toggleFavorite(token, card.dataset.platform, card.dataset.channelId, removing);
      await finishWrite();
    } catch {
      status.textContent = "즐겨찾기를 변경하지 못했습니다.";
    } finally {
      button.disabled = false;
    }
  }

  const addCategoryBtn = document.querySelector(".favorites-add-category");
  const categoryDialog = document.getElementById("category-dialog");
  const categoryDialogTitle = document.getElementById("category-dialog-title");
  const categoryName = document.getElementById("category-name");
  const categoryConfirmBtn = categoryDialog?.querySelector('button[value="confirm"]');
  let dialogMode = "add";
  let renameTarget = "";

  function openCategoryDialog(mode, currentName = "") {
    if (!(categoryDialog instanceof HTMLDialogElement) || !(categoryName instanceof HTMLInputElement)) {
      return;
    }
    dialogMode = mode;
    renameTarget = currentName;
    if (categoryDialogTitle) {
      categoryDialogTitle.textContent = mode === "rename" ? "카테고리 이름 변경" : "새 카테고리";
    }
    if (categoryConfirmBtn) {
      categoryConfirmBtn.textContent = mode === "rename" ? "변경" : "추가";
    }
    categoryName.value = currentName;
    categoryDialog.showModal();
  }

  if (addCategoryBtn && categoryDialog instanceof HTMLDialogElement && categoryName instanceof HTMLInputElement) {
    categoryDialog.addEventListener("close", () => {
      if (categoryDialog.returnValue !== "confirm") {
        return;
      }
      const nextName = categoryName.value.trim();
      if (!nextName || nextName.length > 100 || nextName === DEFAULT_CATEGORY) {
        return;
      }
      if (dialogMode === "rename" && renameTarget && renameTarget !== nextName) {
        void renameCategory(renameTarget, nextName);
        return;
      }
      const customCategories = readList(storageKeys.customCategories);
      if (!customCategories.includes(nextName)) {
        customCategories.push(nextName);
        writeJson(storageKeys.customCategories, customCategories);
        render();
      }
    });
    addCategoryBtn.addEventListener("click", (event) => {
      event.stopPropagation();
      openCategoryDialog("add");
    });
  }

  bindStreamToggles();
  void load();
  return {
    refresh: load,
    setAfterWrite(callback) {
      afterWrite = callback;
    },
    setOnLoaded(callback) {
      onLoaded = callback;
    },
  };
}
