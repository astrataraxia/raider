// 즐겨찾기 카테고리 그룹화, 정렬, 순서 변경의 순수 로직을 담당한다.
export const DEFAULT_CATEGORY = "기본";

export function groupFavorites(favoritesIterable, customCategories = []) {
  const grouped = Object.create(null);
  const allCategories = new Set([DEFAULT_CATEGORY]);
  for (const cat of customCategories) {
    if (!cat) {
      continue;
    }
    allCategories.add(cat);
    if (!grouped[cat]) {
      grouped[cat] = [];
    }
  }
  for (const fav of favoritesIterable) {
    const cat = fav.category || DEFAULT_CATEGORY;
    allCategories.add(cat);
    if (!grouped[cat]) {
      grouped[cat] = [];
    }
    grouped[cat].push(fav);
  }
  return { grouped, allCategories };
}

export function sortCategories(allCategories, categoryOrder = []) {
  const orderMap = Object.create(null);
  categoryOrder.forEach((cat, index) => {
    orderMap[cat] = index;
  });
  return Array.from(allCategories).sort((a, b) => {
    const idxA = orderMap[a] !== undefined ? orderMap[a] : 999999;
    const idxB = orderMap[b] !== undefined ? orderMap[b] : 999999;
    if (idxA !== idxB) {
      return idxA - idxB;
    }
    if (a === DEFAULT_CATEGORY) {
      return -1;
    }
    if (b === DEFAULT_CATEGORY) {
      return 1;
    }
    return a.localeCompare(b);
  });
}

export function sortCategoryItems(items) {
  return [...items].sort((a, b) => {
    const aLive = a.status === "live" ? 1 : 0;
    const bLive = b.status === "live" ? 1 : 0;
    if (aLive !== bLive) {
      return bLive - aLive;
    }
    if (a.status === "live" && (a.viewerCount || 0) !== (b.viewerCount || 0)) {
      return (b.viewerCount || 0) - (a.viewerCount || 0);
    }
    return a.streamerName.localeCompare(b.streamerName);
  });
}

export function reorderList(list, fromItem, toItem) {
  const next = Array.from(list);
  const fromIdx = next.indexOf(fromItem);
  const toIdx = next.indexOf(toItem);
  if (fromIdx < 0 || toIdx < 0 || fromIdx === toIdx) {
    return null;
  }
  next.splice(fromIdx, 1);
  next.splice(toIdx, 0, fromItem);
  return next;
}

export function renameInList(list, oldName, newName) {
  const out = [];
  const seen = new Set();
  for (const item of list) {
    const mapped = item === oldName ? newName : item;
    if (mapped && !seen.has(mapped)) {
      seen.add(mapped);
      out.push(mapped);
    }
  }
  return out;
}

export function removeFromList(list, name) {
  return list.filter((item) => item !== name);
}
