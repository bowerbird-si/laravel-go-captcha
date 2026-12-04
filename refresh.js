document.addEventListener("click", async (event) => {
    const button = event.target.closest("button[data-captcha-refresh]");
    const image = button?.closest("[data-captcha-field]")?.querySelector("img[data-captcha-url]");
    const key = image?.nextElementSibling;
    if (!key?.matches('input[type="hidden"]') || button.disabled) return;

    button.disabled = true;
    try {
        const response = await fetch(image.dataset.captchaUrl, { headers: { Accept: "application/json" } });
        if (!response.ok) return;
        const challenge = await response.json();
        image.src = challenge.img;
        key.value = challenge.key;
    } catch {
        // Keep the current challenge available if the refresh fails.
    } finally {
        button.disabled = false;
    }
});
