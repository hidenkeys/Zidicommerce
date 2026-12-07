export function accountInitials(user: { first_name?: string; last_name?: string; email?: string }) {
  const initials = [user.first_name, user.last_name].map(name => name?.trim().slice(0, 1) ?? "").join("");
  return (initials || user.email?.trim().slice(0, 1) || "?").toUpperCase();
}

export function catalogueCount(count: number, kind: "categories" | "products" | "variants") {
  const singular = { categories: "category", products: "product", variants: "variant" };
  return `${count} ${count === 1 ? singular[kind] : kind}`;
}
