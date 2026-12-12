package domain

type RecoveryScope struct {
	UserID, SourceDeviceID, TargetDeviceID, TargetFingerprint string
}

type RecoveryMessage struct {
	MessageID, ChatID, SenderDeviceID, ClientMsgID string
	Type, Data, IV, Key                            string
	Seq                                            int64
}

type RestoredKey struct {
	MessageID string
	Key       string
}
