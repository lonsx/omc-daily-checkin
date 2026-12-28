(() => {
  try {
    const token = 'SamanthaDoubao/2.33.5';
    const proto = Navigator.prototype;
    const origUA = Object.getOwnPropertyDescriptor(proto, 'userAgent')?.get?.call(navigator) || navigator.userAgent || '';
    const origApp = Object.getOwnPropertyDescriptor(proto, 'appVersion')?.get?.call(navigator) || navigator.appVersion || '';
    if (!origUA.includes('SamanthaDoubao')) {
      const spoofedUA = origUA + ' ' + token;
      const spoofedApp = origApp.includes('SamanthaDoubao') ? origApp : origApp + ' ' + token;
      Object.defineProperty(proto, 'userAgent', {
        get: () => spoofedUA,
        configurable: true,
      });
      Object.defineProperty(proto, 'appVersion', {
        get: () => spoofedApp,
        configurable: true,
      });
    }
    if (navigator.userAgentData && Array.isArray(navigator.userAgentData.brands)) {
      const origData = navigator.userAgentData;
      const brands = origData.brands.some((b) => String(b.brand || '').includes('Samantha'))
        ? origData.brands
        : origData.brands.concat([{ brand: 'SamanthaDoubao', version: '2.33.5' }]);
      const wrapped = {
        brands,
        mobile: origData.mobile,
        platform: origData.platform,
        toJSON: () => ({ brands, mobile: origData.mobile, platform: origData.platform }),
        getHighEntropyValues: async (hints) => {
          const base = await origData.getHighEntropyValues(hints);
          return Object.assign({}, base, {
            brands,
            fullVersionList: Array.isArray(base.fullVersionList)
              ? base.fullVersionList.concat([{ brand: 'SamanthaDoubao', version: '2.33.5' }])
              : base.fullVersionList,
          });
        },
      };
      Object.defineProperty(proto, 'userAgentData', {
        get: () => wrapped,
        configurable: true,
      });
    }
  } catch (_) {}

  // Lightly observe /landing/checkin response (read-only) so the extension can report exact code/msg
  try {
    const origFetch = window.fetch;
    if (typeof origFetch === 'function' && !window.__omcFetchWrapped) {
      window.__omcFetchWrapped = true;
      window.fetch = async function (...args) {
        const resp = await origFetch.apply(this, args);
        try {
          const urlStr = String((args[0] && args[0].url) || args[0] || '');
          if (urlStr.includes('/alice/ug/campaign/landing/checkin')) {
            resp.clone().text().then((t) => {
              window.__omcDoubaoLastCheckin = t.slice(0, 180);
            }).catch(() => {});
          }
        } catch (_) {}
        return resp;
      };
    }
  } catch (_) {}
})();
