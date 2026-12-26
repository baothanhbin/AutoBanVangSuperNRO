using System;
using Mod.Core;
using ModKit;

namespace Mod.Gom
{
    public sealed class GomPlugin : ModPluginBase
    {
        private readonly GomBridge _bridge;
        private readonly GomEngine _engine;
        private int _capSeq;
        private byte[] _activeCapPng;
        private string _activeCapChallenge;
        private long _lastCapSendAt;
        private int _capRetries;

        public override string Name => "AutoGomVP";

        public GomPlugin()
        {
            _bridge = new GomBridge();
            _engine = new GomEngine(_bridge);
        }

        public override void OnInit(Win32Host host)
        {
            string pf = ModConfig.GetExtra("profileFile");
            if (!string.IsNullOrEmpty(pf)) _engine.Config = GomRuntimeConfig.FromFile(pf);
            string role = ModConfig.GetExtra("role");
            if (!string.IsNullOrEmpty(role)) _engine.Config.Role = role.Trim().ToLowerInvariant();
			_engine.SetAutoEnabled(!_engine.Config.AutoPauseRequested);
            _bridge.Start(_engine.Config.Role);
        }

        public override void OnTick(int frameTick, long nowMs)
        {
            _bridge.PumpCommands(_engine);
            _engine.Tick(nowMs);
            TickCaptchaRetry(nowMs);
            _bridge.MaybeSendTelemetry(_engine, nowMs);
        }

        private void TickCaptchaRetry(long nowMs)
        {
            bool active = GameScr.instance != null && GameScr.instance.mobCapcha != null;
            if (!active)
            {
                _activeCapPng = null;
                _activeCapChallenge = null;
                _capRetries = 0;
                return;
            }
            if (_activeCapPng == null || CaptchaSender.Instance.PendingCount > 0) return;

            bool forceNow = _engine.ConsumeCaptchaRetryRequested();
            if (forceNow || (_capRetries < 6 && nowMs - _lastCapSendAt >= 8000L))
            {
                if (forceNow) _capRetries = 0;
                else _capRetries++;
                _lastCapSendAt = nowMs;
                _bridge.SendCaptcha("cap_" + (++_capSeq) + "_" + nowMs, _activeCapPng, _activeCapChallenge ?? "");
            }
        }

        public override bool OnTradeInviteFilter(int playerId)
        {
            if (_engine.Trade.ShouldAcceptIncomingTrade(playerId))
            {
                Service.gI().giaodich(1, playerId, -1, -1);
                return true;
            }
            return true;
        }

        public override void OnTradeEvent(sbyte action, int playerId, int friendMoney)
        {
            _engine.Trade.OnTradeEvent(action, playerId, friendMoney);
        }

        public override bool OnTeleportShipIntercept(int charId, sbyte shipType) => shipType > 0;
        public override void OnZoneListReceived() => _engine.OnZoneListReceived();

        public override void OnDialog(string text)
        {
            if (_engine.Trade.IsActive) CrashDiagnostics.Mark("trade_dialog " + (text ?? ""));
            string f = ModConfig.Fold(text ?? "");
            if (f.Contains("saitaikhoan", StringComparison.Ordinal) || f.Contains("saimatkhau", StringComparison.Ordinal) || f.Contains("bikhoa", StringComparison.Ordinal))
                _bridge.SendEvent("fatal_error", text);
            else if (f.Contains("baotri", StringComparison.Ordinal))
                _bridge.SendEvent("server_maintenance", text);
        }

        public override void OnCaptchaImage(byte[] pngBytes, string challenge)
        {
            _activeCapPng = pngBytes;
            _activeCapChallenge = challenge ?? "";
            _capRetries = 0;
            _lastCapSendAt = Environment.TickCount64;
            _bridge.SendCaptcha("cap_" + (++_capSeq) + "_" + _lastCapSendAt, pngBytes, _activeCapChallenge);
        }

        public override void OnCaptchaExploded()
        {
            _activeCapPng = null;
            _activeCapChallenge = null;
            _capRetries = 0;
        }

        public override void OnDisconnected(bool isMainSession)
        {
            if (isMainSession)
            {
                _activeCapPng = null;
                _activeCapChallenge = null;
                _capRetries = 0;
                _engine.OnDisconnected();
            }
        }

        public override void OnShutdown() => _bridge.Stop();
    }
}
