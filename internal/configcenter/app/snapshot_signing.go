package app

import (
	"context"
	"encoding/json"

	"github.com/admin-frame/admin-frame/internal/configcenter/domain"
	"github.com/admin-frame/admin-frame/internal/shared/apperr"
	"github.com/admin-frame/admin-frame/pkg/configclient"
)

// valueHashFromJSON 按 canonical ValueJSON 计算 release / 快照条目 value_hash。
//
// 禁止直接照抄 ItemVersion.ValueHash：迁移 000066 后存量行可能仍是
// SHA-256(legacy 文本)，与 ValueJSON 不一致。
func valueHashFromJSON(valueJSON json.RawMessage) (string, error) {
	hash, err := domain.HashValueJSONErr(valueJSON)
	if err != nil {
		return "", apperr.Internal("hash config value failed", err)
	}
	return hash, nil
}

// realignReleaseItemHashes 按各条目指向的版本 ValueJSON 重算 ValueHash。
func realignReleaseItemHashes(ctx context.Context, items domain.ItemRepository,
	entries []domain.ReleaseItem) ([]domain.ReleaseItem, error) {
	out := make([]domain.ReleaseItem, 0, len(entries))
	for _, entry := range entries {
		version, err := items.GetVersion(ctx, entry.ItemID, entry.ItemVersion)
		if err != nil {
			return nil, translate(err)
		}
		hash, err := valueHashFromJSON(version.ValueJSON)
		if err != nil {
			return nil, err
		}
		entry.ValueHash = hash
		out = append(out, entry)
	}
	return out, nil
}

// toSnapshotItems 把发布条目转换为快照契约中的指纹条目。
func toSnapshotItems(items []domain.ReleaseItem) []configclient.Item {
	converted := make([]configclient.Item, 0, len(items))
	for _, item := range items {
		converted = append(converted, configclient.Item{
			ConfigKey:   item.ConfigKey,
			ItemID:      item.ItemID,
			ItemVersion: item.ItemVersion,
			ValueHash:   item.ValueHash,
		})
	}
	return converted
}

// applySignature 已废弃签名（ADR-0016）；清空签名列并返回原 release。
func applySignature(_ any, release domain.Release) (domain.Release, error) {
	release.SnapshotKeyID = ""
	release.SnapshotSignature = ""
	return release, nil
}
