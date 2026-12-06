package services

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/vmware/govmomi/view"
	"github.com/vmware/govmomi/vim25/mo"
)

const vmBackupMarker = "guestinfo.msmp.lastSuccessfulBackup"

type BackupProbeReport struct {
	Platform    string            `json:"platform"`
	CheckedAt   time.Time         `json:"checked_at"`
	MaxAgeHours int               `json:"max_age_hours"`
	Source      string            `json:"source"`
	Items       []BackupProbeItem `json:"items"`
	Warnings    []string          `json:"warnings"`
}

type BackupProbeItem struct {
	ID           string     `json:"id"`
	Name         string     `json:"name"`
	Status       string     `json:"status"`
	LastBackupAt *time.Time `json:"last_backup_at,omitempty"`
	Evidence     string     `json:"evidence,omitempty"`
	Detail       string     `json:"detail"`
}

func newBackupReport(platform, source string, hours int) BackupProbeReport {
	return BackupProbeReport{Platform: platform, CheckedAt: time.Now().UTC(), MaxAgeHours: hours,
		Source: source, Items: []BackupProbeItem{}, Warnings: []string{}}
}

func (r *BackupProbeReport) dateEvidence(item *BackupProbeItem, date time.Time, evidence string) {
	t := date.UTC()
	item.Evidence = evidence
	if t.After(r.CheckedAt) {
		item.Status, item.Detail = "unknown", "证据时间晚于探测时间，请核对系统时钟"
		return
	}
	item.LastBackupAt = &t
	if t.Before(r.CheckedAt.Add(-time.Duration(r.MaxAgeHours) * time.Hour)) {
		item.Status, item.Detail = "stale", "最近一次可见备份证据已超出时间窗口"
	} else {
		item.Status, item.Detail = "fresh", "时间窗口内有备份证据"
	}
}

func (r *BackupProbeReport) orderItems() {
	sort.Slice(r.Items, func(i, j int) bool {
		if r.Items[i].Name == r.Items[j].Name {
			return r.Items[i].ID < r.Items[j].ID
		}
		return r.Items[i].Name < r.Items[j].Name
	})
}

// Some file and PBS storage backends only include the guest ID in the volume ID.
var archiveGuest = regexp.MustCompile(`(?:^|[:/])(?:vzdump-(qemu|lxc)-([0-9]+)-|backup/(vm|ct)/([0-9]+)/)`)

func archiveGuestIdentity(archive PVEBackupContent) (int, string) {
	if m := archiveGuest.FindStringSubmatch(archive.VolID); m != nil {
		id, _ := strconv.Atoi(m[2] + m[4])
		if archive.VMID != 0 && id != archive.VMID {
			return 0, ""
		}
		switch m[3] {
		case "vm":
			return id, "qemu"
		case "ct":
			return id, "lxc"
		}
		return id, m[1]
	}
	return archive.VMID, ""
}

// ProbeBackups looks for backup volumes across the visible cluster. An offline
// node or inaccessible storage can hide newer copies, including after migration.
func (c *PVEClient) ProbeBackups(ctx context.Context, hours int) (BackupProbeReport, error) {
	report := newBackupReport("pve", "Proxmox VE 备份存储归档", hours)
	resources, err := c.ClusterResources(ctx)
	if err != nil || resources == nil {
		return report, fmt.Errorf("无法读取 Proxmox VE 资源清单")
	}
	latest := map[int]PVEBackupContent{}
	invalid := map[int]bool{}
	guestTypes := map[int]string{}
	for _, resource := range resources {
		if resource.Type == "qemu" || resource.Type == "lxc" {
			guestTypes[resource.VMID] = resource.Type
		}
	}
	storesRead := 0
	for _, node := range resources {
		if node.Type != "node" {
			continue
		}
		if node.Status != "online" {
			report.Warnings = append(report.Warnings, "节点 "+node.Node+" 离线，未检查该节点的备份存储")
			continue
		}
		if err := ctx.Err(); err != nil {
			return report, err
		}
		var storage []PVEStorage
		path := "/nodes/" + url.PathEscape(node.Node) + "/storage?content=backup"
		if err := c.do(ctx, http.MethodGet, path, nil, &storage); err != nil || storage == nil {
			report.Warnings = append(report.Warnings, "无法读取节点 "+node.Node+" 的备份存储列表")
			continue
		}
		for _, s := range storage {
			label := node.Node + "/" + s.Storage
			if s.Active != 1 {
				report.Warnings = append(report.Warnings, "备份存储 "+label+" 不可用")
				continue
			}
			archives, err := c.ListBackupContent(ctx, node.Node, s.Storage)
			if err != nil {
				report.Warnings = append(report.Warnings, "无法读取备份存储 "+label)
				continue
			}
			storesRead++
			unidentified := false
			for _, archive := range archives {
				id, kind := archiveGuestIdentity(archive)
				if id == 0 {
					unidentified = true
					continue
				}
				if kind != "" && kind != guestTypes[id] {
					continue
				}
				if archive.VolID == "" || archive.CTime <= 0 || archive.CTime > time.Now().Unix() {
					invalid[id] = true
					continue
				}
				if latest[id].CTime < archive.CTime {
					latest[id] = archive
				}
			}
			if unidentified {
				report.Warnings = append(report.Warnings, "存储 "+label+" 含无法匹配到虚拟机或容器的备份归档")
			}
		}
	}
	if err := ctx.Err(); err != nil {
		return report, err
	}
	if storesRead == 0 {
		report.Warnings = append(report.Warnings, "未读取到可检查的备份存储，请核对存储配置与读取权限")
	}
	report.CheckedAt = time.Now().UTC()
	for _, guest := range resources {
		if (guest.Type != "qemu" && guest.Type != "lxc") || guest.Template != 0 {
			continue
		}
		item := BackupProbeItem{ID: strconv.Itoa(guest.VMID), Name: guest.Name,
			Status: "missing", Detail: "在已检查的备份存储中未找到该 VMID 的归档"}
		if archive, ok := latest[guest.VMID]; ok {
			report.dateEvidence(&item, time.Unix(archive.CTime, 0), archive.VolID)
		}
		if item.Status != "fresh" {
			switch {
			case invalid[guest.VMID]:
				item.Status, item.Detail = "unknown", "存在缺少有效时间或卷标识的归档，无法确定最新备份时间"
			case len(report.Warnings) != 0:
				item.Status, item.Detail = "unknown", "部分备份证据不可读取，无法判断最近一次备份"
			}
		}
		report.Items = append(report.Items, item)
	}
	report.orderItems()
	return report, nil
}

// ProbeBackups reads the completion marker published by a backup job. Snapshots
// and VM configuration changes do not independently attest to a backup.
func (m *VSphereManager) ProbeBackups(ctx context.Context, hours int) (BackupProbeReport, error) {
	report := newBackupReport("vsphere", "备份作业写入的虚拟机标记 "+vmBackupMarker, hours)
	kinds := []string{"VirtualMachine"}
	manager := view.NewManager(m.client.Client)
	v, err := manager.CreateContainerView(ctx, m.client.ServiceContent.RootFolder, kinds, true)
	if err != nil {
		return report, err
	}
	defer v.Destroy(ctx)
	var vms []mo.VirtualMachine
	if err := v.Retrieve(ctx, kinds, []string{"name", "config.template", "config.extraConfig"}, &vms); err != nil {
		return report, err
	}
	report.CheckedAt = time.Now().UTC()
	for _, vm := range vms {
		if vm.Config != nil && vm.Config.Template {
			continue
		}
		item := BackupProbeItem{ID: vm.Reference().Value, Name: vm.Name, Status: "unknown", Detail: "未发现备份作业写入的成功时间标记"}
		if vm.Config == nil {
			item.Detail = "无法读取该虚拟机的配置"
		} else {
			for _, setting := range vm.Config.ExtraConfig {
				if setting == nil {
					continue
				}
				option := setting.GetOptionValue()
				if option == nil || option.Key != vmBackupMarker {
					continue
				}
				raw, _ := option.Value.(string)
				t, err := time.Parse(time.RFC3339, strings.TrimSpace(raw))
				if err != nil {
					item.Detail = "备份成功时间标记格式无效，应为 RFC3339"
				} else {
					report.dateEvidence(&item, t, vmBackupMarker)
				}
				break
			}
		}
		report.Items = append(report.Items, item)
	}
	report.orderItems()
	return report, nil
}
