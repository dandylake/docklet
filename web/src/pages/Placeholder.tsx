export function Placeholder({ title }: { title: string }) {
  return (
    <section class="page" aria-label={title}>
      <div style="padding: 14px 16px">
        <h1 style="font-size: 18px; font-weight: 600">{title}</h1>
      </div>
    </section>
  );
}

export function NotFound() {
  return (
    <section class="page" aria-label="Not found">
      <div style="padding: 48px 16px; text-align: center; display: flex; flex-direction: column; gap: 10px; align-items: center">
        <h1 style="font-size: 18px; font-weight: 600">This page doesn't exist</h1>
        <a class="btn" href="/containers">Go to containers</a>
      </div>
    </section>
  );
}
