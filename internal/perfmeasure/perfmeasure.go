package perfmeasure

const (
 PriorityIdle uint32 = 0x00000040
 PriorityNormal uint32 = 0x00000020
 PriorityHigh uint32 = 0x00000080
 PriorityRealtime uint32 = 0x00000100
 PriorityAboveNormal uint32 = 0x00008000
 PriorityBelowNormal uint32 = 0x00004000
)

type PriorityState struct {
 PID uint32
 CreationTime100ns uint64
 ExecutablePath string
 PriorityClass uint32
}

func ReadPriority(pid uint32)(PriorityState,error){return readPriorityPlatform(pid)}
func SetPriorityClass(pid uint32,creationTime100ns uint64,priorityClass uint32)error{return setPriorityPlatform(pid,creationTime100ns,priorityClass)}
