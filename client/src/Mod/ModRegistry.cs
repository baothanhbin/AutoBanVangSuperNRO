using ModKit;
using Mod.Core;
using Mod.Gom;

namespace Mod
{
    public static class ModRegistry
    {
        public static void RegisterSelfTests()
        {
            GomSelfTest.Register();
        }

        public static void RegisterAll()
        {
            ModHost.Register(SessionGuard.Instance);
            ModHost.Register(CaptchaSender.Instance);
            ModHost.Register(SurvivalGuard.Instance);
            ModHost.Register(MapRouter.Instance);
            ModHost.Register(new GomPlugin());
        }
    }
}
